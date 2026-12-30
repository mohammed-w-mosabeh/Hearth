package confhist

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Limits of the store.
const (
	KeepAll    = 90 * 24 * time.Hour  // every snapshot
	KeepWeekly = 365 * 24 * time.Hour // then one a week
	MaxBytes   = 200 << 20
	maxChanges = 5000 // listed in one snapshot

	// rules changes when what may be kept changes: the next snapshot then
	// reads every file again.
	rules = 1

	maxManifest = 64 << 20
	maxMeta     = 16 << 20
)

// Store is the folder, in root's hands and 0700.
//
//	blobs/ab/abcd….gz   one content, named by its SHA-256
//	snaps/ID.gz         what was there: every entry
//	snaps/ID.json       what changed since the snapshot before
type Store struct{ Dir string }

// Snapshot is the second file: small, and enough for the timeline.
type Snapshot struct {
	ID      string   `json:"id"`
	Time    int64    `json:"time"`  // Unix ms
	Since   int64    `json:"since"` // of the snapshot before, 0 for the first
	Entries int      `json:"entries"`
	Changes []Change `json:"changes"`
	More    int      `json:"more,omitempty"`   // changes past maxChanges
	Merged  int      `json:"merged,omitempty"` // older snapshots that were folded into this one
}

type manifest struct {
	Rules   int      `json:"rules"`
	Entries []*Entry `json:"entries"`
}

var idRe = lazyre.New(`^\d{8}T\d{6}\.\d{3}$`)

// ValidID reports whether s has the form of a snapshot's ID.
func ValidID(s string) bool { return idRe.MatchString(s) }

const idForm = "20060102T150405.000"

// ErrNone means that the snapshot or content is not there.
var ErrNone = errors.New("no such snapshot")

func (s *Store) snap(name string) string { return filepath.Join(s.Dir, "snaps", name) }

func (s *Store) blob(sha string) string { return filepath.Join(s.Dir, "blobs", sha[:2], sha+".gz") }

func (s *Store) init() error {
	for _, d := range []string{s.Dir, filepath.Join(s.Dir, "blobs"), filepath.Join(s.Dir, "snaps")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// lock keeps two snapshots, or a snapshot and an undo, apart.
func (s *Store) lock(ctx context.Context) (func(), error) {
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) // #nosec G115 -- a descriptor
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, errors.New("another run of the config history is still going")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// IDs lists the snapshots, oldest first. One without both files was cut off
// and does not count.
func (s *Store) IDs() ([]string, error) {
	names, err := os.ReadDir(filepath.Join(s.Dir, "snaps"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	have := map[string]int{}
	for _, e := range names {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && ValidID(id) {
			have[id] |= 1
		} else if id, ok := strings.CutSuffix(e.Name(), ".gz"); ok && ValidID(id) {
			have[id] |= 2
		}
	}
	var out []string
	for id, n := range have {
		if n == 3 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

// Snapshot reads what changed.
func (s *Store) Snapshot(id string) (*Snapshot, error) {
	if !ValidID(id) {
		return nil, ErrNone
	}
	b, err := readBounded(s.snap(id+".json"), maxMeta)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	var v Snapshot
	if err := json.Unmarshal(b, &v); err != nil || v.ID != id {
		return nil, fmt.Errorf("snapshot %s is damaged", id)
	}
	return &v, nil
}

func (s *Store) readManifest(id string) (*manifest, error) {
	if !ValidID(id) {
		return nil, ErrNone
	}
	b, err := unzip(s.snap(id+".gz"), maxManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, fmt.Errorf("snapshot %s is damaged", id)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("snapshot %s is damaged", id)
	}
	return &m, nil
}

// Entries reads everything that was there, by entry ID.
func (s *Store) Entries(id string) (map[string]*Entry, error) {
	m, err := s.readManifest(id)
	if err != nil {
		return nil, err
	}
	return byID(m.Entries), nil
}

func byID(list []*Entry) map[string]*Entry {
	out := make(map[string]*Entry, len(list))
	for _, e := range list {
		out[e.ID] = e
	}
	return out
}

// Content reads one content and checks that it is the one it is named after.
func (s *Store) Content(sha string) ([]byte, error) {
	if len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return nil, ErrNone
	}
	b, err := unzip(s.blob(sha), maxContent)
	if err != nil {
		return nil, fmt.Errorf("the content could not be read: %w", err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != sha {
		return nil, errors.New("the kept content is damaged")
	}
	return b, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- a name of the store's own form
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("too large")
	}
	return b, err
}

func unzip(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- a name of the store's own form
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(z, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("too large")
	}
	return b, err
}

// write puts a file in place in one step.
func write(path string, b []byte, zip bool) error {
	if zip {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		if _, err := z.Write(b); err != nil {
			return err
		}
		if err := z.Close(); err != nil {
			return err
		}
		b = buf.Bytes()
	}
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- see readBounded
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func (s *Store) putContent(sha string, b []byte) error {
	p := s.blob(sha)
	if _, err := os.Lstat(p); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return write(p, b, true)
}

// flush asks the disk to have everything before the manifest names it.
func (s *Store) flush() error {
	d, err := os.Open(s.Dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return unix.Syncfs(int(d.Fd())) // #nosec G115 -- a descriptor
}

func (s *Store) save(snap *Snapshot, entries map[string]*Entry) error {
	list := make([]*Entry, 0, len(entries))
	for _, e := range entries {
		list = append(list, e)
	}
	slices.SortFunc(list, func(a, b *Entry) int { return cmp.Compare(a.Path, b.Path) })
	b, err := json.Marshal(manifest{Rules: rules, Entries: list})
	if err != nil {
		return err
	}
	if err := s.flush(); err != nil {
		return err
	}
	if err := write(s.snap(snap.ID+".gz"), b, true); err != nil {
		return err
	}
	return s.saveMeta(snap)
}

func (s *Store) saveMeta(snap *Snapshot) error {
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := write(s.snap(snap.ID+".json"), b, false); err != nil {
		return err
	}
	return s.flush()
}

// Size is what the store takes on the disk.
func (s *Store) Size() int64 {
	var n int64
	_ = filepath.WalkDir(s.Dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // what cannot be read counts as nothing
		}
		if fi, err := d.Info(); err == nil {
			n += (fi.Size() + 4095) &^ 4095 // whole blocks
		}
		return nil
	})
	return n
}

func sortChanges(c []Change) {
	slices.SortFunc(c, func(a, b Change) int { return cmp.Compare(a.At().Path, b.At().Path) })
}

// Newest is the ID of the newest snapshot, "" for none.
func (s *Store) Newest() string {
	ids, err := s.IDs()
	if err != nil || len(ids) == 0 {
		return ""
	}
	return ids[len(ids)-1]
}
