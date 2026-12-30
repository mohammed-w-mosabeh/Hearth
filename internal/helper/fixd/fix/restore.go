package fix

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Manifest is one restore point: /var/lib/hearth/tabib/restore/<id>.json.
// It is written, and on disk, before the first change, so a fix can be
// undone without Hearth, its database or the recipe.
type Manifest struct {
	proto.Fix
	RecipeHash string    `json:"recipe_sha256"`
	BootID     string    `json:"boot_id"` // the boot it was applied in
	Entries    []Entry   `json:"entries"`
	Settings   []Setting `json:"settings"`
	// Regen are the units to start again after the files are gone.
	Regen []string `json:"regenerators"`
	Param string   `json:"kernel_param"`
	// WasConfig are packages whose configuration was left on the disk
	// before: they are removed and not purged.
	WasConfig []string      `json:"packages_had_config"`
	Symptom   proto.Symptom `json:"symptom"`

	damaged bool
}

// Entry is one path a fix writes.
type Entry struct {
	Path    string `json:"path"` // absolute
	Existed bool   `json:"existed"`
	// Before is the old content's hash, and its name under backups/.
	Before string `json:"sha256_before"`
	After  string `json:"sha256_after"`
	Mode   uint32 `json:"mode"`
	UID    uint32 `json:"uid"`
	GID    uint32 `json:"gid"`
	// Section marks a shared file: only the part between the recipe's
	// markers is ours.
	Section bool `json:"section"`
	// Dirs are the directories made for it, deepest first.
	Dirs []string `json:"dirs_created"`
}

// Setting is one sysfs value.
type Setting struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func rel(p string) string { return strings.TrimPrefix(p, "/") }

// maxFile bounds a system file the engine reads.
const maxFile = 4 << 20

func readAll(r *os.Root, name string) ([]byte, error) {
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err == nil && len(b) > maxFile {
		return nil, errors.New("too long")
	}
	return b, err
}

func syncDir(r *os.Root, dir string) error {
	d, err := r.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// writeAtomic puts content at name: a temporary file in the same folder,
// fsync, rename, fsync of the folder. A cut in between leaves either the
// old or the new file. uid and gid are set when they are not our own.
func writeAtomic(r *os.Root, name string, content []byte, mode fs.FileMode, uid, gid uint32) (err error) {
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	dir := path.Dir(name)
	tmp := path.Join(dir, ".hearth-tabib-"+hex.EncodeToString(id[:])+".tmp")
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = r.Remove(tmp)
		}
	}()
	if _, err = f.Write(content); err != nil {
		return err
	}
	if int(uid) != os.Geteuid() || int(gid) != os.Getegid() {
		if err = f.Chown(int(uid), int(gid)); err != nil {
			return err
		}
	}
	if err = f.Chmod(mode); err != nil { // the umask does not apply here
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = r.Rename(tmp, name); err != nil {
		return err
	}
	return syncDir(r, dir)
}

// makeDirs creates the missing folders above name and returns them deepest
// first, as absolute paths.
func makeDirs(r *os.Root, name string) ([]string, error) {
	missing := missingDirs(r, name)
	for i := len(missing) - 1; i >= 0; i-- {
		d := rel(missing[i])
		if err := r.Mkdir(d, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { // #nosec G301 -- folders of /etc are readable
			return missing, err
		}
		if err := r.Chmod(d, 0o755); err != nil { // #nosec G302 -- as above, whatever the umask
			return missing, err
		}
		if err := syncDir(r, path.Dir(d)); err != nil {
			return missing, err
		}
	}
	return missing, nil
}

func missingDirs(r *os.Root, name string) []string {
	out := []string{}
	for d := path.Dir(name); d != "." && d != "/"; d = path.Dir(d) {
		if _, err := r.Stat(d); err == nil {
			break
		}
		out = append(out, "/"+d)
	}
	return out
}

// entry records name as it is now.
func (e *Engine) entry(r *os.Root, name string, section bool) (Entry, []byte, error) {
	en := Entry{Path: "/" + name, Section: section, Dirs: missingDirs(r, name), Mode: 0o644, UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())} // #nosec G115 -- ids are not negative
	fi, err := r.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return en, nil, nil
	}
	if err != nil {
		return en, nil, err
	}
	if !fi.Mode().IsRegular() {
		return en, nil, errors.New("not a regular file")
	}
	b, err := readAll(r, name)
	if err != nil {
		return en, nil, err
	}
	en.Existed, en.Before, en.Mode = true, sum(b), uint32(fi.Mode().Perm())
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		en.UID, en.GID = st.Uid, st.Gid
	}
	return en, b, nil
}

func ownedByUs(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// backup keeps content under its hash.
func backup(state *os.Root, content []byte) error {
	if err := state.Mkdir("backups", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	name := "backups/" + sum(content)
	if _, err := state.Stat(name); err == nil {
		return nil
	}
	return writeAtomic(state, name, content, 0o600, uint32(os.Geteuid()), uint32(os.Getegid())) // #nosec G115 -- ids are not negative
}

func save(state *os.Root, m Manifest) error {
	if err := state.Mkdir("restore", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(state, "restore/"+strconv.FormatInt(m.ID, 10)+".json", append(b, '\n'), 0o600, uint32(os.Geteuid()), uint32(os.Getegid())) // #nosec G115 -- ids are not negative
}

// manifests reads every restore point, oldest first.
func manifests(state *os.Root) ([]Manifest, error) {
	d, err := state.Open("restore")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := d.Readdirnames(-1)
	_ = d.Close()
	if err != nil {
		return nil, err
	}
	var out []Manifest
	for _, n := range names {
		id, err := strconv.ParseInt(strings.TrimSuffix(n, ".json"), 10, 64)
		if err != nil || id < 1 || !strings.HasSuffix(n, ".json") {
			continue
		}
		b, err := readAll(state, "restore/"+n)
		if err != nil {
			return nil, err
		}
		var m Manifest
		if err := json.Unmarshal(b, &m); err != nil || m.ID != id {
			// Shown, and never touched: it must not stop the undo of others.
			m = Manifest{damaged: true, Fix: proto.Fix{ID: id, Recipe: "unknown", Version: 1, Title: "?", Risk: proto.RiskSystem, Takes: proto.TakesNow,
				State: proto.FixFailed, Error: "the restore point is damaged", Paths: []string{}, Packages: []string{}}}
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Manifest) int { return int(a.ID - b.ID) })
	return out, nil
}

// cut removes the recipe's sections from a shared file.
func cut(b []byte, id string) []byte {
	begin, end := "# hearth-tabib begin "+id+"\n", "# hearth-tabib end "+id+"\n"
	s := string(b)
	for {
		i := strings.Index(s, begin)
		if i < 0 || i > 0 && s[i-1] != '\n' {
			return []byte(s)
		}
		j := strings.Index(s[i:], end)
		if j < 0 {
			return []byte(s)
		}
		s = s[:i] + s[i+j+len(end):]
	}
}
