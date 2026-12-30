// Package sysroot reads system files under a root path (docs/specs/
// hissa-tabib.md, Phase 3), so Tabib's probes run the same on the live
// system ("/") and on a captured fixture tree in CI.
//
// It only reads. Names are relative to the root ("sys/class/backlight"),
// and os.Root keeps every lookup inside it: a symlink that leaves the root
// is an error, not a read. Sizes are bounded, because the content is
// firmware's and drivers', not ours.
package sysroot

import (
	"bufio"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
)

const (
	// MaxText bounds one attribute (Text), MaxValue what is kept of it.
	MaxText  = 4096
	MaxValue = 200
	// MaxEntries bounds one directory listing.
	MaxEntries = 4096
)

// Root is an open root directory.
type Root struct {
	r *os.Root
}

// Open opens dir as a root.
func Open(dir string) (*Root, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Root{r: r}, nil
}

// Close closes the root.
func (r *Root) Close() error { return r.r.Close() }

// Read returns at most limit bytes of name.
func (r *Root) Read(name string, limit int64) ([]byte, error) {
	f, err := r.r.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}

// Text returns a one-value attribute, cleaned; "" when it cannot be read.
func (r *Root) Text(name string) string {
	b, err := r.Read(name, MaxText)
	if err != nil {
		return ""
	}
	return Clean(string(b), MaxValue)
}

// Lines calls fn for each line of name, up to limit bytes, until fn
// returns false. A line longer than 1 MiB ends the read with an error.
func (r *Root) Lines(name string, limit int64, fn func(line string) bool) error {
	f, err := r.r.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(io.LimitReader(f, limit))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if !fn(sc.Text()) {
			return nil
		}
	}
	return sc.Err()
}

// Exists reports whether name exists.
func (r *Root) Exists(name string) bool {
	_, err := r.r.Stat(name)
	return err == nil
}

// List returns the entry names of dir, sorted; none when it cannot be
// read.
func (r *Root) List(dir string) []string {
	f, err := r.r.Open(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	names, _ := f.Readdirnames(MaxEntries)
	slices.Sort(names)
	return names
}

// Glob returns the existing paths matching pattern, whose segments follow
// path.Match, sorted per directory.
func (r *Root) Glob(pattern string) []string {
	found := []string{""}
	for seg := range strings.SplitSeq(pattern, "/") {
		var next []string
		for _, base := range found {
			if !strings.ContainsAny(seg, `*?[\`) {
				if p := path.Join(base, seg); r.Exists(p) {
					next = append(next, p)
				}
				continue
			}
			dir := base
			if dir == "" {
				dir = "."
			}
			for _, n := range r.List(dir) {
				if ok, err := path.Match(seg, n); err == nil && ok {
					next = append(next, path.Join(base, n))
				}
			}
		}
		found = next
	}
	return found
}

// Clean makes s one line of valid, printable text of at most limit bytes.
func Clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	s = strings.TrimSpace(s)
	if len(s) > limit {
		s = strings.TrimSpace(strings.ToValidUTF8(s[:limit], ""))
	}
	return s
}
