package restic

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Node is a file, folder or link in a run.
type Node struct {
	Name string    `json:"name,omitempty"`
	Path string    `json:"path"`
	Type string    `json:"type"` // file, dir, symlink, ...
	Size int64     `json:"size"`
	Mode uint32    `json:"mode"`
	Time time.Time `json:"mtime"`
	// Snapshot is the newest run that has this version of it.
	Snapshot string `json:"snapshot,omitempty"`
}

// MaxNodes is how many a list may have.
const MaxNodes = 5000

// List returns what is right below a folder of a run. more says that there is
// more than MaxNodes; found is false when the folder is not in the run.
func (r Repo) List(ctx context.Context, id, dir string) (nodes []Node, more, found bool, err error) {
	nodes = []Node{}
	out := &lines{do: func(b []byte) {
		var m struct {
			Kind string `json:"message_type"`
			Node
		}
		if json.Unmarshal(b, &m) != nil || m.Kind != "node" || m.Path == "" {
			return
		}
		if m.Path == dir {
			found = true
			return
		}
		found = true
		if len(nodes) >= MaxNodes {
			more = true
			return
		}
		nodes = append(nodes, m.Node)
	}}
	res, err := r.Run(ctx, out, r.Env, safeexec.ResticList(id, dir)...)
	out.end()
	return nodes, more, found, r.reason(ctx, res, exitMessage(res.Stderr), err)
}

func exitMessage(stderr []byte) (last string) {
	for _, l := range bytes.Split(stderr, []byte("\n")) {
		var m message
		if json.Unmarshal(l, &m) == nil && m.Type == "exit_error" {
			last = m.Message
		}
	}
	return last
}

// Find looks for a pattern in the runs of a machine, newest run first. The
// same version of a file is there once, with the newest run that has it.
func (r Repo) Find(ctx context.Context, host, pattern string) (nodes []Node, more bool, err error) {
	var all []struct {
		Matches  []Node `json:"matches"`
		Snapshot string `json:"snapshot"`
	}
	if err := r.collect(ctx, 64<<20, &all, safeexec.ResticFind(host, pattern)); err != nil {
		return nil, false, err
	}
	runs, err := r.Runs(ctx, host)
	if err != nil {
		return nil, false, err
	}
	at := map[string]time.Time{}
	for _, s := range runs {
		at[s.ID] = s.Time
	}
	slices.SortStableFunc(all, func(a, b struct {
		Matches  []Node `json:"matches"`
		Snapshot string `json:"snapshot"`
	}) int {
		return at[b.Snapshot].Compare(at[a.Snapshot])
	})
	type version struct {
		path string
		size int64
		time int64
	}
	seen := map[version]bool{}
	nodes = []Node{}
	for _, run := range all {
		for _, n := range run.Matches {
			v := version{n.Path, n.Size, n.Time.UnixNano()}
			if seen[v] {
				continue
			}
			if len(nodes) >= MaxNodes {
				return nodes, true, nil
			}
			seen[v] = true
			n.Snapshot = run.Snapshot
			nodes = append(nodes, n)
		}
	}
	return nodes, false, nil
}

var errEnough = errors.New("enough")

type head struct {
	buf  *bytes.Buffer
	most int
	cut  bool
}

func (h *head) Write(p []byte) (int, error) {
	room := h.most - h.buf.Len()
	if len(p) > room {
		h.buf.Write(p[:room])
		h.cut = true
		return room, errEnough
	}
	return h.buf.Write(p)
}

// Dump returns the first bytes of a file in a run; cut says that it goes on.
func (r Repo) Dump(ctx context.Context, id, file string, most int) (data []byte, cut bool, err error) {
	h := &head{buf: &bytes.Buffer{}, most: most}
	res, err := r.Run(ctx, h, r.Env, safeexec.ResticDump(id, file)...)
	if h.cut {
		return h.buf.Bytes(), true, nil
	}
	return h.buf.Bytes(), false, r.reason(ctx, res, exitMessage(res.Stderr), err)
}

// Restored is what a restore did.
type Restored struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Restore writes what the patterns in the file include match into target;
// without the file it writes everything and reads it back. bad are the files
// that could not be restored, count how many there were. They come with an
// error.
func (r Repo) Restore(ctx context.Context, id, target, include string, progress func(Status)) (done Restored, bad []Unread, count int, err error) {
	args := safeexec.ResticRestore(id, target, include)
	if include == "" {
		args = safeexec.ResticRehearse(id, target)
	}
	err = r.call(ctx, func(m message) {
		switch m.Type {
		case "status":
			if progress != nil {
				s := m.Status
				s.FilesDone, s.BytesDone = max(s.FilesDone, m.FilesRestored), max(s.BytesDone, m.BytesRestored)
				progress(s)
			}
		case "summary":
			done = Restored{Files: m.TotalFiles, Bytes: cmp.Or(m.BytesRestored, m.TotalBytes)}
		case "error":
			count++
			if len(bad) < maxFiles && m.Item != "" && !slices.ContainsFunc(bad, func(u Unread) bool { return u.Path == m.Item }) {
				bad = append(bad, Unread{Path: m.Item, Why: r.clean(m.Error.Message)})
			}
		}
	}, args)
	return done, bad, count, err
}

// Lost is a file that needs a broken pack.
type Lost struct {
	Path string
	Run  time.Time // the newest run that has it
}

// Lost lists files that need the packs, up to most of them.
func (r Repo) Lost(ctx context.Context, packs []string, most int) ([]Lost, error) {
	if len(packs) == 0 {
		return nil, nil
	}
	var all []struct {
		Path string    `json:"path"`
		Time time.Time `json:"time"`
	}
	if err := r.collect(ctx, 64<<20, &all, safeexec.ResticPacks(packs[:min(len(packs), 50)]...)); err != nil {
		return nil, err
	}
	var out []Lost
	at := map[string]int{}
	for _, l := range all {
		if i, ok := at[l.Path]; ok {
			if l.Time.After(out[i].Run) {
				out[i].Run = l.Time
			}
			continue
		}
		if l.Path == "" || len(out) >= most {
			continue
		}
		at[l.Path] = len(out)
		out = append(out, Lost{l.Path, l.Time})
	}
	return out, nil
}

// Repair drops what is broken from the repository. What the machine still has
// of it is stored again by the next run, which makes older runs whole too.
func (r Repo) Repair(ctx context.Context, packs []string) error {
	// Packs that are gone leave the index first. Naming them later would end
	// the repair of the others.
	if err := r.call(ctx, nil, safeexec.ResticRepairIndex()); err != nil || len(packs) == 0 {
		return err
	}
	there := map[string]bool{}
	list := &lines{do: func(b []byte) { there[string(b)] = true }}
	res, err := r.Run(ctx, list, r.Env, safeexec.ResticPackList()...)
	list.end()
	if err = r.reason(ctx, res, "", err); err != nil {
		return err
	}
	packs = slices.DeleteFunc(slices.Clone(packs), func(p string) bool { return !there[p] })
	if len(packs) == 0 {
		return nil
	}
	return r.call(ctx, nil, safeexec.ResticRepairPacks(packs...))
}

// RepairRuns takes files that still cannot be read out of the runs.
func (r Repo) RepairRuns(ctx context.Context) error {
	return r.call(ctx, nil, safeexec.ResticRepairRuns())
}

// Measure says how many files a Restore would write and how large they are.
func (r Repo) Measure(ctx context.Context, id, target, include string) (Restored, error) {
	var done Restored
	err := r.call(ctx, func(m message) {
		if m.Type == "summary" {
			done = Restored{Files: m.TotalFiles, Bytes: m.TotalBytes}
		}
	}, safeexec.ResticMeasure(id, target, include))
	return done, err
}
