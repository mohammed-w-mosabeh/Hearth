package fusha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/docker"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// What the system keeps (spec 4.2, F8): no file of these is Fusha's to
// move, so each is cleaned by who owns it, and named by an ID in place of a
// path. A step's ID also carries what it was previewed with:
// "system.journal?max_size_mb=500".
const (
	aptID     = "system.apt"
	journalID = "system.journal"
	coresID   = "system.coredump"
	trashID   = "system.trash"
	flatpakID = "system.flatpak"
	snapID    = "system.snap"
	junkIDs   = "system."

	trashKey = "fusha.trash"
)

// Reasons of the broker and the package managers, next to clean's.
const (
	denied   clean.Reason = "denied"
	noBroker clean.Reason = "no_broker"
	needed   clean.Reason = "needed"
)

// Package is one the Packages page can remove, with everything around it.
type Package struct {
	ID    string `json:"id"`   // name:arch
	Kind  string `json:"kind"` // kernel, auto or config
	Bytes int64  `json:"bytes"`
}

// errand is a step that somebody else carries out.
type errand struct {
	method  string // broker, package, trash or docker
	command string // what it comes to, to show
	call    string // the broker's method
	params  any
	unused  discovery.Unused
	before  int64

	// Docker's.
	kind, id string
	days     int
	named    bool   // a volume with a name: only by itself, its name typed
	app      string // the Hearth app it belongs to
	fixed    bool   // only shown
}

func isJunk(id string) bool {
	return strings.HasPrefix(id, junkIDs) || strings.HasPrefix(id, dockerIDs)
}

// errandOf reads a step's ID. Everything in it is checked again where it is
// used: by the broker, or against what is there now.
func errandOf(id string) (errand, bool) {
	base, raw, _ := strings.Cut(id, "?")
	q, err := url.ParseQuery(raw)
	if err != nil {
		return errand{}, false
	}
	if strings.HasPrefix(base, dockerIDs) {
		return dockerErrand(base, q)
	}
	n := func(key string) int { v, _ := strconv.Atoi(q.Get(key)); return v }
	switch base {
	case aptID:
		return errand{method: "broker", command: "apt-get " + q.Get("mode"), call: "space.apt_clean", params: broker.AptCleanParams{Mode: q.Get("mode")}}, q.Has("mode")
	case journalID:
		if q.Has("max_age_days") {
			d := n("max_age_days")
			return errand{method: "broker", command: fmt.Sprintf("journalctl --vacuum-time=%dd", d), call: "space.journal_vacuum", params: broker.JournalParams{MaxAgeDays: &d}}, true
		}
		mb := n("max_size_mb")
		return errand{method: "broker", command: fmt.Sprintf("journalctl --vacuum-size=%dM", mb), call: "space.journal_vacuum", params: broker.JournalParams{MaxSizeMB: &mb}}, q.Has("max_size_mb")
	case coresID:
		return errand{method: "broker", call: "space.coredump_clean", params: broker.CoreDumpParams{OlderThanDays: n("older_than_days")}}, q.Has("older_than_days")
	case trashID:
		before, err := strconv.ParseInt(q.Get("before"), 10, 64)
		return errand{method: "trash", before: before}, err == nil && before > 0
	case flatpakID:
		u := discovery.Unused{Manager: "flatpak", ID: q.Get("id")}
		_, ref, ok := strings.Cut(u.ID, "/")
		return errand{method: "package", command: "flatpak uninstall " + ref, unused: u}, ok
	case snapID:
		u := discovery.Unused{Manager: "snap", ID: q.Get("id"), Revision: q.Get("revision")}
		return errand{method: "package", command: "snap remove " + u.ID + " --revision=" + u.Revision, unused: u}, u.ID != "" && u.Revision != ""
	}
	return errand{}, false
}

func junkID(base string, kv ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return base + "?" + q.Encode()
}

// junk looks at all of it as it is now.
func (s *Service) junk(ctx context.Context, set Settings) []Finding {
	now := s.cfg.Now()
	var out []Finding
	add := func(f Finding) {
		f.Confidence, f.kind = "exact", "command"
		if e, ok := errandOf(f.catalogID); ok && e.method == "broker" {
			f.kind = "broker"
		}
		at := "/" // where Flatpak and snapd keep theirs
		if f.Path != "" {
			at = f.Path
		}
		var st syscall.Stat_t
		if f.Bytes > 0 && syscall.Lstat(at, &st) == nil {
			f.dev = st.Dev
			out = append(out, f)
		}
	}
	add(Finding{Category: "apt", Title: "apt", Path: s.cfg.Archives, Bytes: archives(s.cfg.Archives), Label: "redownload", Why: "apt", Preselect: true,
		catalogID: junkID(aptID, "mode", set.AptMode)})
	limit := junkID(journalID, "max_size_mb", strconv.Itoa(set.JournalMB))
	if set.JournalDays > 0 {
		limit = junkID(journalID, "max_age_days", strconv.Itoa(set.JournalDays))
	}
	add(Finding{Category: "journal", Title: "journald", Path: s.cfg.Journal, Bytes: vacuum(s.cfg.Journal, set, now), Label: "permanent", Why: "journal", catalogID: limit})
	cores, oldest := olderThan(s.cfg.Cores, now.AddDate(0, 0, -set.CoreDays))
	add(Finding{Category: "coredump", Title: "systemd-coredump", Path: s.cfg.Cores, Bytes: cores, Label: "permanent", Why: "coredump", LastActivity: oldest,
		catalogID: junkID(coresID, "older_than_days", strconv.Itoa(set.CoreDays))})
	if s.cfg.Unused != nil {
		for _, u := range s.cfg.Unused(ctx) {
			f := Finding{Category: u.Manager, Title: u.Name, Bytes: u.Bytes, Label: "redownload", Why: u.Manager, catalogID: junkID(flatpakID, "id", u.ID)}
			if u.Manager == "snap" {
				f.catalogID = junkID(snapID, "id", u.ID, "revision", u.Revision)
			}
			add(f)
		}
	}
	before := now.AddDate(0, 0, -set.TrashDays).Unix()
	if t, err := s.trashed(ctx, clean.OpTrash, before, s.cfg.Now().UnixNano()); err != nil {
		s.cfg.Log.Warn("fusha: the trash was not measured", "err", err)
	} else {
		if raw, err := json.Marshal(t); err == nil {
			if err := s.cfg.DB.SetSetting(ctx, trashKey, raw); err != nil {
				s.cfg.Log.Warn("fusha: the trash's size was not stored", "err", err)
			}
		}
		add(Finding{Category: "trash", Title: "Trash", Path: s.cfg.Trash, Bytes: t.OldBytes, Label: "permanent", Why: "trash", LastActivity: t.Oldest,
			catalogID: junkID(trashID, "before", strconv.FormatInt(before, 10))})
	}
	return out
}

// archives is what the packages apt keeps take.
func archives(dir string) int64 {
	var total int64
	files(dir, func(name string, fi fs.FileInfo) {
		if strings.HasSuffix(name, ".deb") {
			total += blocks(fi)
		}
	})
	return total
}

// olderThan is what dir's own files last changed before then take.
func olderThan(dir string, before time.Time) (total int64, oldest string) {
	var first int64
	files(dir, func(_ string, fi fs.FileInfo) {
		if at := fi.ModTime(); at.Before(before) {
			total += blocks(fi)
			if first == 0 || at.Unix() < first {
				first = at.Unix()
			}
		}
	})
	return total, stamp(first)
}

// vacuum is what journalctl would delete: whole files that are no longer
// written to, the oldest first.
func vacuum(dir string, set Settings, now time.Time) int64 {
	type file struct {
		at   time.Time
		size int64
	}
	var all, gone int64
	var closed []file
	machines, _ := os.ReadDir(dir)
	for _, m := range machines {
		if !m.IsDir() {
			continue
		}
		files(filepath.Join(dir, m.Name()), func(name string, fi fs.FileInfo) {
			if !strings.HasSuffix(name, ".journal") && !strings.HasSuffix(name, ".journal~") {
				return
			}
			all += blocks(fi)
			if strings.Contains(name, "@") || strings.HasSuffix(name, "~") {
				closed = append(closed, file{fi.ModTime(), blocks(fi)})
			}
		})
	}
	slices.SortFunc(closed, func(a, b file) int { return a.at.Compare(b.at) })
	for _, f := range closed {
		if set.JournalDays > 0 && !f.at.Before(now.AddDate(0, 0, -set.JournalDays)) || set.JournalDays == 0 && all-gone <= int64(set.JournalMB)<<20 {
			break
		}
		gone += f.size
	}
	return gone
}

// files calls do for each regular file directly in dir.
func files(dir string, do func(name string, fi fs.FileInfo)) {
	list, _ := os.ReadDir(dir)
	for _, d := range list {
		if !d.Type().IsRegular() {
			continue
		}
		if fi, err := d.Info(); err == nil {
			do(d.Name(), fi)
		}
	}
}

func blocks(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return fi.Size()
}

// trashed has the worker measure the trash folders, or empty them of what is
// older than before. What Fusha holds stays.
func (s *Service) trashed(ctx context.Context, op string, before, n int64) (clean.Trashed, error) {
	var out clean.Trashed
	held, err := s.held(ctx, `1`)
	if err != nil {
		return out, err
	}
	req := clean.Request{Op: op, Before: before, Except: []string{}}
	for _, h := range held {
		req.Except = append(req.Except, h.trash)
	}
	for _, m := range s.mounts(ctx) {
		req.Tops = append(req.Tops, m.Path)
	}
	name := "trash"
	if op == clean.OpEmpty {
		name = "empty"
	}
	lines, err := s.send(ctx, name, n, req)
	if err != nil {
		return out, err
	}
	l, ok := lines[0]
	switch {
	case !ok || l.Trashed == nil:
		return out, errors.New("fusha: no answer about the trash")
	case l.Reason != "":
		s.cfg.Log.Warn("fusha: not all of the trash went", "err", l.Detail)
		return *l.Trashed, l.Reason
	}
	return *l.Trashed, nil
}

// Trash is what the trash held when it was last looked at; nil if never.
func (s *Service) Trash(ctx context.Context) *clean.Trashed {
	raw, ok, err := s.cfg.DB.Setting(ctx, trashKey)
	var t clean.Trashed
	if err != nil || !ok || json.Unmarshal(raw, &t) != nil {
		return nil
	}
	return &t
}

// lookAgain replaces the system's findings of the last scan.
func (s *Service) lookAgain(ctx context.Context) error {
	sc, _, ok, err := s.lastScan(ctx)
	if err != nil || !ok {
		return err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	found := append(s.junk(ctx, set), s.dockers(ctx, set)...)
	tx, err := s.cfg.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fusha_findings WHERE scan_id = ? AND (catalog_id LIKE 'system.%' OR catalog_id LIKE 'docker.%')`, sc.ID); err != nil {
		return err
	}
	for _, f := range found {
		if err := insertFinding(ctx, tx, sc.ID, f); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// junkSteps are the plan's steps for findings of the system, each measured
// again.
func (s *Service) junkSteps(ctx context.Context, want []Finding) ([]Step, []Refused, error) {
	if len(want) == 0 {
		return nil, nil, nil
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	var now []Finding
	isDocker := func(f Finding) bool { return strings.HasPrefix(f.catalogID, dockerIDs) }
	if slices.ContainsFunc(want, isDocker) {
		now = s.dockers(ctx, set)
	}
	if !slices.ContainsFunc(want, isDocker) || slices.ContainsFunc(want, func(f Finding) bool { return !isDocker(f) }) {
		now = append(now, s.junk(ctx, set)...)
	}
	var steps []Step
	var refused []Refused
	for _, f := range want {
		i := slices.IndexFunc(now, func(x Finding) bool { return sameJunk(x.catalogID, f.catalogID) })
		if i < 0 {
			refused = append(refused, Refused{Title: f.Title, Reason: string(clean.Gone)})
			continue
		}
		n := now[i]
		e, ok := errandOf(n.catalogID)
		if !ok {
			return nil, nil, fmt.Errorf("fusha: not a step: %q", n.catalogID)
		}
		if n.InUseBy != "" || e.fixed {
			refused = append(refused, Refused{Title: f.Title, Reason: string(clean.Busy), By: n.InUseBy})
			continue
		}
		steps = append(steps, Step{Finding: f.ID, Title: n.Title, Path: n.Path, Bytes: n.Bytes - n.Shared, Label: n.Label, Method: e.method, Command: e.command, Status: "pending", catalog: n.catalogID})
	}
	return steps, refused, nil
}

// sameJunk compares two IDs, leaving out the time the trash is emptied up
// to, which is later in each look.
func sameJunk(a, b string) bool {
	return a == b || strings.HasPrefix(a, trashID+"?") && strings.HasPrefix(b, trashID+"?")
}

// runErrand carries out a step of the system.
func (s *Service) runErrand(ctx context.Context, st Step) clean.Line {
	out := clean.Line{N: st.op, Reason: clean.Failed}
	e, ok := errandOf(st.catalog)
	if !ok || e.method != st.Method {
		out.Detail = "not a step"
		return out
	}
	if err := s.starts(ctx, st); err != nil {
		out.Detail = err.Error()
		return out
	}
	var err error
	switch e.method {
	case "broker":
		if s.cfg.Broker == nil {
			err = broker.ErrUnavailable
		} else {
			err = s.cfg.Broker.Call(ctx, e.call, e.params, nil)
		}
	case "package":
		if s.cfg.RemoveUnused == nil {
			err = pkgs.ErrNeeded
		} else {
			err = s.cfg.RemoveUnused(ctx, e.unused)
		}
	case "docker":
		if s.cfg.Broker == nil {
			err = broker.ErrUnavailable
		} else {
			err = docker.Reclaim(ctx, s.cfg.Broker, e.kind, e.id, e.days, e.named)
		}
	case "trash":
		_, err = s.trashed(ctx, clean.OpEmpty, e.before, st.op)
	}
	if err == nil {
		return clean.Line{N: st.op}
	}
	out.Reason, out.Detail = refusal(err), err.Error()
	return out
}

// refusal is why a step failed, as a code.
func refusal(err error) clean.Reason {
	var be *broker.Error
	var r clean.Reason
	switch {
	case errors.As(err, &r):
		return r
	case errors.Is(err, pkgs.ErrNeeded):
		return needed
	case errors.Is(err, broker.ErrNotMember), errors.As(err, &be) && be.Code == broker.CodeUnauthorized:
		return denied
	case errors.Is(err, broker.ErrUnavailable):
		return noBroker
	case errors.As(err, &be) && be.Code == broker.CodeConflict:
		return clean.Busy
	case errors.As(err, &be) && be.Code == broker.CodeNotFound:
		return clean.Gone
	}
	d := strings.ToLower(err.Error())
	if strings.Contains(d, "not authorized") || strings.Contains(d, "not allowed for user") || strings.Contains(d, "access denied") {
		return denied
	}
	return clean.Failed
}
