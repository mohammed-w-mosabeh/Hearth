// Package catalog holds the caches Fusha knows (docs/specs/fusha.md 11.3):
// where each one is, how it comes back, and how it is cleaned. The entries
// are embedded TOML files. They name paths and fixed commands, and nothing
// the user or a project wrote ever reaches them.
package catalog

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

//go:embed data/*.toml
var dataFS embed.FS

// MaxFileSize bounds one catalog file.
const MaxFileSize = 64 << 10

const (
	maxEntries = 64
	maxPaths   = 12
	maxText    = 300
)

// Label says how a thing comes back once it is gone (spec 5.1).
type Label string

// Recovery labels.
const (
	Rebuild    Label = "rebuild"
	Redownload Label = "redownload"
	Restorable Label = "restorable"
	Permanent  Label = "permanent"
)

// Kinds of cleaning.
const (
	// KindTool runs the tool's own cleanup command, as the user.
	KindTool = "tool_command"
	// KindHold moves the paths into the hold area.
	KindHold = "hold"
	// KindModels lists models one by one and removes the chosen ones with
	// the tool's own command. The code for it is per tool.
	KindModels = "models"
	// KindReport only shows the size and the command to type.
	KindReport = "report"
)

// Clean is how an entry is cleaned.
type Clean struct {
	Kind string   `toml:"kind"`
	Argv []string `toml:"argv"`
	// Frees is "unused" when the command keeps what is still referenced,
	// so the size on screen is an upper bound.
	Frees string `toml:"frees"`
}

// Entry is one cache.
type Entry struct {
	ID         string   `toml:"id"`
	Name       string   `toml:"name"`
	Ecosystem  string   `toml:"ecosystem"`
	Category   string   `toml:"category"`
	Paths      []string `toml:"paths"`
	Label      Label    `toml:"label"`
	Confidence string   `toml:"confidence"`
	Clean      Clean    `toml:"clean"`
	// Fallback is what happens when the tool is not installed: "hold", or
	// "none" where moving the folder would break something.
	Fallback string `toml:"fallback"`
	// BlockedWhileRunning names processes (comm) that lock the entry.
	BlockedWhileRunning []string `toml:"blocked_while_running"`
	// BlockedByPath locks the entry while one of these is a folder with
	// something in it.
	BlockedByPath []string `toml:"blocked_by_path"`
	// NeverPreselect keeps the entry unticked whatever its label.
	NeverPreselect bool   `toml:"never_preselect"`
	RestoreHint    string `toml:"restore_hint"`
	Note           string `toml:"note"`
	Source         string `toml:"source"`
	// VerifiedOn is the date the paths and the command were checked, and
	// VerifiedBy how: "run" (in an empty home) or "source" (read in the
	// tool's own code or documentation).
	VerifiedOn   string `toml:"verified_on"`
	VerifiedBy   string `toml:"verified_by"`
	VerifiedWith string `toml:"verified_with"`
}

var (
	idRe        = lazyre.New(`^[a-z0-9]{1,20}\.[a-z0-9]+(?:-[a-z0-9]+)*$`)
	argRe       = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]*$|^--?[a-z][a-z-]*$`)
	commRe      = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9 ._+-]{0,14}$`)
	segmentRe   = lazyre.New(`^(?:\*|[A-Za-z0-9._][A-Za-z0-9._ -]*)$`)
	sourceRe    = lazyre.New(`^https://[a-z0-9.-]+/[A-Za-z0-9._~/%@-]*$`)
	ecosystems  = []string{"node", "php", "python", "go", "rust", "jvm", "dotnet", "dart", "ai", "browsers", "editors", "desktop"}
	categories  = []string{"cache", "ai_model", "editor", "version_manager", "thumbnail", "browser_cache"}
	labels      = []Label{Rebuild, Redownload, Restorable}
	confidences = []string{"exact", "heuristic"}
	kinds       = []string{KindTool, KindHold, KindModels, KindReport}
	fallbacks   = []string{"", "hold", "none"}
)

// Load reads and checks the embedded catalog.
func Load() ([]Entry, error) { return load(dataFS) }

func load(fsys fs.FS) ([]Entry, error) {
	files, err := fs.Glob(fsys, "data/*.toml")
	if err != nil {
		return nil, err
	}
	var all []Entry
	seen := map[string]bool{}
	for _, f := range files {
		raw, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, err
		}
		es, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path.Base(f), err)
		}
		for _, e := range es {
			if seen[e.ID] {
				return nil, fmt.Errorf("%s: %s is listed twice", path.Base(f), e.ID)
			}
			seen[e.ID] = true
		}
		all = append(all, es...)
	}
	return all, nil
}

// Parse reads and checks one catalog file.
func Parse(raw []byte) ([]Entry, error) {
	if len(raw) > MaxFileSize {
		return nil, errors.New("the file is too large")
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("the file is not UTF-8 text")
	}
	var f struct {
		Cache []Entry `toml:"cache"`
	}
	md, err := toml.NewDecoder(bytes.NewReader(raw)).Decode(&f)
	if err != nil {
		return nil, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("unknown key %q", und[0].String())
	}
	if len(f.Cache) > maxEntries {
		return nil, errors.New("too many entries")
	}
	for i := range f.Cache {
		if err := f.Cache[i].check(); err != nil {
			return nil, fmt.Errorf("entry %d (%.40q): %w", i+1, f.Cache[i].ID, err)
		}
	}
	return f.Cache, nil
}

func (e *Entry) check() error {
	eco, _, _ := strings.Cut(e.ID, ".")
	switch {
	case !idRe.MatchString(e.ID) || len(e.ID) > 60:
		return errors.New("bad id")
	case !slices.Contains(ecosystems, e.Ecosystem) || eco != e.Ecosystem:
		return errors.New("bad ecosystem")
	case !slices.Contains(categories, e.Category):
		return errors.New("bad category")
	case !slices.Contains(labels, e.Label):
		return errors.New("bad label")
	case !slices.Contains(confidences, e.Confidence):
		return errors.New("bad confidence")
	case !text(e.Name, 1, 60) || !text(e.RestoreHint, 1, maxText) || !text(e.Note, 0, maxText) || !text(e.VerifiedWith, 1, 80):
		return errors.New("name, restore_hint, note or verified_with is missing or too long")
	case !sourceRe.MatchString(e.Source):
		return errors.New("source must be an https link")
	case e.VerifiedBy != "run" && e.VerifiedBy != "source":
		return errors.New("verified_by must be run or source")
	case len(e.Paths) == 0 || len(e.Paths) > maxPaths || len(e.BlockedByPath) > maxPaths:
		return errors.New("wrong number of paths")
	case !slices.Contains(fallbacks, e.Fallback):
		return errors.New("bad fallback")
	}
	if _, err := time.Parse(time.DateOnly, e.VerifiedOn); err != nil {
		return errors.New("verified_on must be a date")
	}
	for _, p := range slices.Concat(e.Paths, e.BlockedByPath) {
		if err := checkPath(p); err != nil {
			return fmt.Errorf("path %.80q: %w", p, err)
		}
	}
	for _, c := range e.BlockedWhileRunning {
		if !commRe.MatchString(c) {
			return fmt.Errorf("bad process name %.40q", c)
		}
	}
	return e.checkClean()
}

func (e *Entry) checkClean() error {
	c := e.Clean
	if !slices.Contains(kinds, c.Kind) {
		return errors.New("bad clean kind")
	}
	if c.Frees != "" && (c.Frees != "unused" || c.Kind != KindTool) {
		return errors.New("bad clean.frees")
	}
	hasArgv := c.Kind == KindTool || c.Kind == KindReport
	if hasArgv != (len(c.Argv) > 1) || len(c.Argv) > 8 {
		return errors.New("clean.argv does not fit the kind")
	}
	for _, a := range c.Argv {
		if !argRe.MatchString(a) || len(a) > 40 {
			return fmt.Errorf("bad argument %.40q", a)
		}
	}
	if (c.Kind == KindTool) != (e.Fallback != "") {
		return errors.New("a tool_command needs a fallback, and nothing else has one")
	}
	if e.Category == "ai_model" && !e.NeverPreselect || e.Category == "version_manager" && !e.NeverPreselect {
		return errors.New("models and toolchains must set never_preselect")
	}
	return nil
}

// text is one line of printable text within the given length.
func text(s string, low, high int) bool {
	n := utf8.RuneCountInString(s)
	if n < low || n > high {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
