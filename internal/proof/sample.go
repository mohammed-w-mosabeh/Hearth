// Package proof shows that a backup can be restored: it picks files right
// after a run, restores them later and compares, checks what is stored, and
// keeps the history of all that (docs/specs/plus.md C4, SECURITY S33). It is
// used by hearthd for the user's files and by the system part as root.
package proof

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// SampleFile is a file whose sum was taken right after a run stored it.
type SampleFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode"`
	Sum  string `json:"sum"`
	Why  string `json:"why"`
	// Live: a program may have been writing to it, so its own order proves
	// nothing.
	Live bool `json:"live,omitempty"`
}

// Sample is what the next real restore is compared with.
type Sample struct {
	Snapshot string       `json:"snapshot"`
	Run      int64        `json:"run"` // when that run began
	Files    []SampleFile `json:"files"`
}

// Why a file is in the sample.
const (
	WhyCanary  = "canary"
	whyFolder  = "folder"
	whyNewest  = "newest"
	whyContent = "content" // a database or an archive
	whyRandom  = "random"
	whyLargest = "largest"
)

const (
	manyNewest  = 5
	manyLargest = 3
	manyRandom  = 10
	manyContent = 3
)

// limits are the most bytes of one file and of a sample. What goes over a
// network is kept small.
func limits(local bool) (one, all int64) {
	if local {
		return 256 << 20, 512 << 20
	}
	return 48 << 20, 96 << 20
}

// Canary writes a small file that is new in each run, so that something of
// each run is always restored.
func Canary(dir, id string, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var b [32]byte
	_, _ = rand.Read(b[:])
	p := filepath.Join(dir, id+".txt")
	return p, os.WriteFile(p, fmt.Appendf(nil, "Hearth restores this file again and again to prove that the backup works.\n%s\n%s\n", now.UTC().Format(time.RFC3339), hex.EncodeToString(b[:])), 0o600)
}

type candidate struct {
	path string
	size int64
	time int64
}

// few keeps the first of a list in order.
type few struct {
	most int
	by   func(a, b candidate) int
	l    []candidate
}

func (f *few) add(c candidate) {
	i, _ := slices.BinarySearchFunc(f.l, c, f.by)
	if i >= f.most {
		return
	}
	f.l = slices.Insert(f.l, i, c)
	f.l = f.l[:min(len(f.l), f.most)]
}

// any keeps a fair choice of a list whose length nobody knows.
type fair struct {
	most int
	seen int64
	l    []candidate
}

func (f *fair) add(c candidate) {
	f.seen++
	if len(f.l) < f.most {
		f.l = append(f.l, c)
		return
	}
	if n, err := rand.Int(rand.Reader, big.NewInt(f.seen)); err == nil && n.Int64() < int64(f.most) {
		f.l[n.Int64()] = c
	}
}

var contentExt = []string{".sqlite", ".sqlite3", ".db", ".zip", ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".epub", ".gz", ".tgz"}

// Choose picks files that did not change since before, and takes their sums.
// skip are folders and files that the run left out.
func Choose(ctx context.Context, folders, skip []string, before time.Time, local bool, first string) ([]SampleFile, error) {
	one, all := limits(local)
	out := map[string]bool{}
	for _, s := range skip {
		out[s] = true
	}
	newest := few{most: manyNewest, by: func(a, b candidate) int { return cmp.Compare(b.time, a.time) }}
	largest := few{most: manyLargest, by: func(a, b candidate) int { return cmp.Compare(b.size, a.size) }}
	random, content := fair{most: manyRandom}, fair{most: manyContent}
	per := make([]fair, len(folders))
	for i, top := range folders {
		per[i].most = 2
		err := filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if out[p] {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if err != nil || !d.Type().IsRegular() || strings.ContainsFunc(p, unicode.IsControl) || strings.ToValidUTF8(p, "") != p {
				return nil //nolint:nilerr // what cannot be read is in the run's own list
			}
			fi, err := d.Info()
			if err != nil || fi.Size() == 0 || fi.Size() > one || !settled(fi, before) {
				return nil //nolint:nilerr // gone since
			}
			c := candidate{p, fi.Size(), fi.ModTime().UnixNano()}
			newest.add(c)
			largest.add(c)
			random.add(c)
			per[i].add(c)
			if slices.Contains(contentExt, strings.ToLower(filepath.Ext(p))) {
				content.add(c)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	files := []SampleFile{}
	have := map[string]bool{}
	take := func(l []candidate, why string, most int) {
		for _, c := range l {
			if most == 0 || ctx.Err() != nil {
				return
			}
			if have[c.path] || c.size > all {
				continue
			}
			f, err := sum(c.path, before)
			if err != nil {
				continue // it changed or went meanwhile
			}
			f.Why = why
			have[c.path], all, most = true, all-f.Size, most-1
			files = append(files, *f)
		}
	}
	if first != "" {
		take([]candidate{{path: first}}, WhyCanary, 1)
	}
	for i := range per {
		take(per[i].l, whyFolder, 1)
	}
	take(newest.l, whyNewest, -1)
	take(content.l, whyContent, -1)
	take(random.l, whyRandom, -1)
	take(largest.l, whyLargest, -1)
	return files, ctx.Err()
}

// Settle is how long before the start of a run a file must have been at rest.
// The kernel's stamps are a few milliseconds behind its clock.
const Settle = 50 * time.Millisecond

// settled says that nothing of a file changed since shortly before.
func settled(fi fs.FileInfo, before time.Time) bool {
	before = before.Add(-Settle)
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.ModTime().Before(before) && time.Unix(st.Ctim.Unix()).Before(before)
}

var errMoving = errors.New("the file changed")

func sum(path string, before time.Time) (*SampleFile, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // #nosec G304 -- one of the user's files that a run stored
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !settled(fi, before) || n != fi.Size() || !fi.Mode().IsRegular() {
		return nil, errMoving
	}
	out := &SampleFile{Path: path, Size: n, Mode: uint32(fi.Mode().Perm()), Sum: hex.EncodeToString(h.Sum(nil))}
	for _, s := range []string{"-wal", "-journal"} {
		out.Live = out.Live || there(path+s)
	}
	return out, nil
}

// Bad is a file that a test found something about.
type Bad struct {
	Path string `json:"path"`
	What string `json:"what"`
	Run  int64  `json:"run"` // the run it is from
}

// What is wrong with a file.
const (
	BadMissing = "missing"
	BadDiffers = "differs"
	BadMode    = "mode"
	BadUnread  = "unread" // the stored data cannot be read
	BadContent = "content"
)

// Compare looks at restored files below at. ill are those that came back as
// they were, but whose content broken finds damaged; it may be nil.
func Compare(ctx context.Context, at string, s Sample, broken func(ctx context.Context, path string) bool) (bad, ill []Bad, bytes int64) {
	for _, f := range s.Files {
		p := filepath.Join(at, f.Path)
		got, err := sum(p, time.Now().Add(time.Hour))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			bad = append(bad, Bad{f.Path, BadMissing, s.Run})
			continue
		case err != nil:
			bad = append(bad, Bad{f.Path, BadUnread, s.Run})
			continue
		case got.Size != f.Size || got.Sum != f.Sum:
			bad = append(bad, Bad{f.Path, BadDiffers, s.Run})
			continue
		case got.Mode != f.Mode:
			bad = append(bad, Bad{f.Path, BadMode, s.Run})
			continue
		}
		bytes += got.Size
		if broken != nil && !f.Live && broken(ctx, p) {
			ill = append(ill, Bad{f.Path, BadContent, s.Run})
		}
	}
	return bad, ill, bytes
}

func there(p string) bool { _, err := os.Lstat(p); return err == nil }
