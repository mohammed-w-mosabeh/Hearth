package filebackup

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Keys keeps the passwords of repositories and the keys of clouds in a file of
// mode 0600 in hearthd's configuration folder. They are not in the database,
// so no copy or export of it carries them. Only the recovery kit shows a
// password, and never the keys of a cloud.
type Keys struct {
	Path string
	mu   sync.Mutex
}

// Entry is what one plan needs.
type Entry struct {
	Password string      `json:"password"`
	Target   restic.Keys `json:"target"`
	// For is the target the keys belong to. For another one they are not used.
	For string `json:"for"`
}

// LogValue keeps an entry out of a log line that is handed one by mistake.
func (Entry) LogValue() slog.Value { return slog.StringValue("(keys)") }

const maxKeyFile = 1 << 20

func (k *Keys) read() (map[string]Entry, error) {
	all := map[string]Entry{}
	f, err := os.OpenFile(k.Path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, errors.New("the backups' key file cannot be opened")
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxKeyFile {
		return nil, errors.New("the backups' key file is not a plain file")
	}
	if json.NewDecoder(f).Decode(&all) != nil {
		return nil, errors.New("the backups' key file cannot be read") // the error could quote a key
	}
	return all, nil
}

// Get returns a plan's entry.
func (k *Keys) Get(plan string) (Entry, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	all, err := k.read()
	e, ok := all[plan]
	return e, ok, err
}

// Put keeps a plan's entry; nil forgets it.
func (k *Keys) Put(plan string, e *Entry) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	all, err := k.read()
	if err != nil {
		return err
	}
	if e == nil {
		delete(all, plan)
	} else {
		all[plan] = *e
	}
	return proof.WriteJSON(k.Path, all)
}

func validKey(s string) bool {
	return len(s) <= 4096 && !strings.ContainsFunc(s, unicode.IsControl) && strings.ToValidUTF8(s, "") == s
}
