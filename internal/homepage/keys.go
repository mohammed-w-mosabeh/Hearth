package homepage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Keys holds what live cards sign in with (SECURITY S28). They live in one
// file of mode 0600 in hearthd's configuration folder and not in the
// database, so that no copy or export of it carries them. A key belongs to
// one service and one origin (scheme, host and port). Nothing here gives a
// value to the page: it learns only which names are set.
type Keys struct {
	Path string

	mu     sync.Mutex
	loaded bool
	all    map[string]keyring // by service ID
}

type keyring struct {
	Origin string            `json:"origin"`
	Values map[string]string `json:"values"`
}

// LogValue keeps a key out of a log line that is handed one by mistake.
func (keyring) LogValue() slog.Value { return slog.StringValue("(keys)") }

const (
	maxKeyLen  = 4096
	maxKeyFile = 4 << 20
)

var errKeyValue = errors.New("a key is one line of at most 4096 characters")

func validKey(s string) error {
	if s == "" || len(s) > maxKeyLen || !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errKeyValue
	}
	return nil
}

func (k *Keys) load() error {
	if k.loaded {
		return nil
	}
	k.all = map[string]keyring{}
	info, err := os.Lstat(k.Path)
	if errors.Is(err, fs.ErrNotExist) {
		k.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxKeyFile {
		return errors.New("the key file is not a plain file")
	}
	b, err := os.ReadFile(k.Path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &k.all); err != nil {
		return errors.New("the key file cannot be read") // the error could quote a key
	}
	k.loaded = true
	return nil
}

func (k *Keys) save() error {
	b, err := json.Marshal(k.all)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(k.Path), ".launcher-keys-*") // mode 0600
	if err != nil {
		return fmt.Errorf("the keys could not be saved: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), k.Path)
	}
	if err != nil {
		return fmt.Errorf("the keys could not be saved: %w", err)
	}
	return nil
}

func keyID(id int64) string { return strconv.FormatInt(id, 10) }

// Set stores values for a service and its origin. A name with "" is
// forgotten. Values of another origin are dropped unless they are kept with
// Move: they were typed for another address.
func (k *Keys) Set(id int64, origin string, values map[string]string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return err
	}
	ring := keyring{Origin: origin, Values: map[string]string{}}
	if old, ok := k.all[keyID(id)]; ok && old.Origin == origin {
		maps.Copy(ring.Values, old.Values)
	}
	for name, v := range values {
		if v == "" {
			delete(ring.Values, name)
			continue
		}
		if err := validKey(v); err != nil {
			return err
		}
		ring.Values[name] = v
	}
	if len(ring.Values) == 0 {
		delete(k.all, keyID(id))
	} else {
		k.all[keyID(id)] = ring
	}
	return k.save()
}

// Move lets a service's keys go to another origin, after the user said so.
func (k *Keys) Move(id int64, origin string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return err
	}
	ring, ok := k.all[keyID(id)]
	if !ok {
		return errors.New("no key is saved")
	}
	ring.Origin = origin
	k.all[keyID(id)] = ring
	return k.save()
}

// get returns a service's keys and the origin they are for.
func (k *Keys) get(id int64) (keyring, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return keyring{}, err
	}
	ring := k.all[keyID(id)]
	return keyring{Origin: ring.Origin, Values: maps.Clone(ring.Values)}, nil
}

// Names tells which keys a service has, and for which origin.
func (k *Keys) Names(id int64) (names []string, origin string) {
	ring, err := k.get(id)
	if err != nil {
		return nil, ""
	}
	return slices.Sorted(maps.Keys(ring.Values)), ring.Origin
}

// Keep forgets the keys of every service that is not in ids.
func (k *Keys) Keep(ids map[int64]bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return err
	}
	n := len(k.all)
	maps.DeleteFunc(k.all, func(id string, _ keyring) bool {
		i, err := strconv.ParseInt(id, 10, 64)
		return err != nil || !ids[i]
	})
	if len(k.all) == n {
		return nil
	}
	return k.save()
}
