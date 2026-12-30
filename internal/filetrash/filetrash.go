// Package filetrash is the action files/trash: a rule's tidying of one folder.
package filetrash

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/pathid"
)

// files/trash (ROADMAP 12.5, SECURITY S16c): the matching files of one
// folder in the home go to the trash, at most 16 a run. Only what
// is one qualifies: the user's own
// regular files, directly in the folder, outside hidden folders, reached
// through no link; each is checked again by device and inode when run.

// Reasons an item is blocked or failed; the UI translates them.
const (
	ReasonChanged = "changed" // not what the preview showed
	ReasonRefused = "refused"
	ReasonError   = "error"
)

// maxSelected is how many files one run moves.
const maxSelected = 16

// Trasher moves files with gio, as the user.
type Trasher struct {
	Home string // resolved
	Gio  string // usually /usr/bin/gio
	// Run runs a command as the user (pkgs.UserRunner.Run).
	Run func(ctx context.Context, desc, path string, argv, env []string) (string, error)
}

// picked is a file as the preview saw it.
type picked struct {
	path     string
	dev, ino uint64
	born     int64
}

// Kind is the action's kind: POST /api/v1/actions/files/trash.
const Kind = "files"

// MaxDays bounds the "older than" parameter.
const MaxDays = 3650

var (
	// folderRe is a folder under the home, written "~/a/b".
	folderRe = lazyre.New(`^~/[^/\x00-\x1f\x7f][^\x00-\x1f\x7f]{0,199}$`)
	// globRe is a file name pattern: no separator, no class or escape
	// (filepath.Match's "[" and "\"), so it reads as typed.
	globRe = lazyre.New(`^[^/\\\[\]\x00-\x1f\x7f]{1,64}$`)
)

// validate validates files/trash's target and params.
func validate(r actions.Request) error {
	if !folderRe.MatchString(r.Target) {
		return errors.New(`target must be a folder in your home, written "~/folder"`)
	}
	rel := strings.TrimPrefix(r.Target, "~/")
	if filepath.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return errors.New("target must be a clean path inside your home")
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return errors.New("target must not be a hidden folder")
		}
	}
	for k := range r.Params {
		if k != "pattern" && k != "days" {
			return fmt.Errorf("unknown param %q", k)
		}
	}
	if !globRe.MatchString(r.Params["pattern"]) {
		return errors.New("pattern must be a file name pattern such as *.iso")
	}
	if _, err := filepath.Match(r.Params["pattern"], ""); err != nil {
		return errors.New("pattern is not valid")
	}
	if d, ok := r.Params["days"]; ok {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 || n > MaxDays || strconv.Itoa(n) != d {
			return fmt.Errorf("days must be 0 to %d", MaxDays)
		}
	}
	return nil
}

// filesFolder is the target's folder, which must be reached through no
// link and be a folder.
func (a *Trasher) filesFolder(target string) (string, error) {
	dir := filepath.Join(a.Home, strings.TrimPrefix(target, "~/"))
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errors.New("the folder does not exist")
	}
	if real != dir {
		return "", errors.New("the folder is reached through a link")
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", errors.New("not a folder")
	}
	return dir, nil
}

func (a *Trasher) plan(ctx context.Context, r actions.Request) (actions.Plan, error) {
	p := actions.Plan{Summary: "move matching files of " + r.Target + " to the trash", Items: []actions.Item{}, Blocked: []actions.Blocked{}}
	if _, err := os.Stat(a.Gio); err != nil {
		return p, actions.Errorf(http.StatusServiceUnavailable, "gio is not installed (package libglib2.0-bin)")
	}
	dir, err := a.filesFolder(r.Target)
	if err != nil {
		p.Blocked = append(p.Blocked, actions.Blocked{Item: actions.Item{ID: r.Target, Name: r.Target, Detail: err.Error()}, Reason: ReasonRefused})
		return p, nil
	}
	days, _ := strconv.Atoi(r.Params["days"])
	cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return p, actions.Errorf(http.StatusInternalServerError, "the folder could not be read")
	}
	type found struct {
		pk   picked
		mod  time.Time
		size int64
	}
	var all []found
	for i, e := range entries {
		if i >= maxScanFiles || ctx.Err() != nil {
			break
		}
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if ok, _ := filepath.Match(r.Params["pattern"], e.Name()); !ok {
			continue
		}
		pk, fi, err := a.check(filepath.Join(dir, e.Name()))
		if err != nil || !fi.ModTime().Before(cut) {
			continue
		}
		all = append(all, found{pk: pk, mod: fi.ModTime(), size: fi.Size()})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].mod.Before(all[j].mod) }) // oldest first
	var state []picked
	for i, f := range all {
		name := filepath.Base(f.pk.path)
		if i >= maxSelected {
			p.Blocked = append(p.Blocked, actions.Blocked{Item: actions.Item{ID: f.pk.path, Name: name,
				Detail: fmt.Sprintf("more than %d files: left for a later run", maxSelected)}, Reason: ReasonRefused})
			continue
		}
		p.Items = append(p.Items, actions.Item{ID: f.pk.path, Name: name, Detail: human(f.size)})
		state = append(state, f.pk)
	}
	p.State = state
	return p, nil
}

// maxScanFiles bounds the entries of the folder looked at.
const maxScanFiles = 20000

// Register adds files/trash. It is destructive: previewed and confirmed, and
// in an automation it waits for approval (S15d).
func (a *Trasher) Register(reg *actions.Registry) {
	reg.Register(actions.Action{Kind: Kind, Name: "trash", Risk: actions.Destructive, Authority: actions.AuthorityNone,
		Validate: validate, Plan: a.plan, Run: a.run})
}

// check says whether path may be trashed.
func (a *Trasher) check(path string) (picked, os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return picked{}, nil, errors.New("not a clean absolute path")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return picked{}, nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) { // #nosec G115 -- a uid
		return picked{}, nil, errors.New("not yours")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || parent != filepath.Dir(path) {
		return picked{}, nil, errors.New("reached through a link")
	}
	rel, err := filepath.Rel(a.Home, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || !fi.Mode().IsRegular() {
		return picked{}, nil, errors.New("not a file in your home")
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return picked{}, nil, errors.New("in a hidden folder")
		}
	}
	return picked{path: path, dev: st.Dev, ino: st.Ino, born: pathid.Born(path)}, fi, nil
}

func (a *Trasher) run(ctx context.Context, _ actions.Request, plan actions.Plan) (actions.Result, error) {
	res := actions.Result{Failed: []actions.Blocked{}, Blocked: plan.Blocked}
	state, _ := plan.State.([]picked)
	argv := []string{"gio", "trash", "--"}
	var kept []string
	for _, want := range state {
		now, _, err := a.check(want.path)
		if err != nil || now != want {
			res.Failed = append(res.Failed, actions.Blocked{Item: actions.Item{ID: want.path, Name: want.path}, Reason: ReasonChanged})
			continue
		}
		kept = append(kept, want.path)
	}
	if len(kept) == 0 {
		return res, nil
	}
	if _, err := a.Run(context.WithoutCancel(ctx), "Move files to the trash", a.Gio, append(argv, kept...), nil); err != nil {
		for _, path := range kept {
			if _, serr := os.Lstat(path); serr != nil { // gio went as far as it could
				res.Done++
				continue
			}
			res.Failed = append(res.Failed, actions.Blocked{Item: actions.Item{ID: path, Name: path, Detail: err.Error()}, Reason: ReasonError})
		}
		return res, nil
	}
	res.Done = len(kept)
	return res, nil
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KiB", n>>10)
}
