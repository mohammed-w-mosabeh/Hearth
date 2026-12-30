// Package mcp lets AI programs on this computer read what Hearth shows
// (docs/specs/plus.md C7, SECURITY S36). It answers the Model Context
// Protocol on hearthd's own 127.0.0.1 listener and only ever reads: its one
// way into Hearth is Config.Get, which hearthd limits to the routes in
// Routes. It imports nothing of Hearth that can change something, which a
// test checks.
package mcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Limits on clients.
const (
	MaxClients  = 16
	maxDays     = 366           // that a client may last
	tokenPrefix = "hearth_mcp_" // #nosec G101 -- how one begins
	stateFile   = "clients.json"
	tokenExt    = ".token"
)

var (
	idRe    = lazyre.New(`^[a-z0-9][a-z0-9-]{0,31}$`)
	tokenRe = lazyre.New(`^hearth_mcp_[A-Za-z0-9_-]{43}$`)

	errNoClient = errors.New("no such client")
	errExists   = errors.New("a client with that name already exists")
	errLimit    = errors.New("too many clients: remove one first")
	errBad      = errors.New("the request is not valid")
	errRemote   = errors.New("this program sends what it reads to a company, so it gets placeholders")
)

// Where what a client reads ends up.
const (
	StaysHere = "stays"   // its model runs on this computer
	Leaves    = "leaves"  // it goes to the company in Kind.Company
	Depends   = "depends" // on the model that is chosen in it
)

// Kind is a program the page has a snippet for.
type Kind struct {
	ID      string `json:"id"`
	Goes    string `json:"goes"`
	Company string `json:"company,omitempty"`
	Tested  bool   `json:"tested"` // by us with the real program, else from its documentation only
}

// Kinds are the programs on the page (docs/research/plus/mcp-clients.md).
var Kinds = []Kind{
	{ID: "claude-code", Goes: Leaves, Company: "Anthropic", Tested: true},
	{ID: "claude-desktop", Goes: Leaves, Company: "Anthropic"},
	{ID: "codex", Goes: Leaves, Company: "OpenAI", Tested: true},
	{ID: "gemini-cli", Goes: Leaves, Company: "Google", Tested: true},
	{ID: "cursor", Goes: Leaves, Company: "Cursor"},
	{ID: "vscode", Goes: Depends},
	{ID: "lm-studio", Goes: StaysHere},
	{ID: "open-webui", Goes: Depends},
	{ID: "ollmcp", Goes: Depends, Tested: true},
	{ID: "other", Goes: Depends},
}

func kind(id string) *Kind {
	if i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.ID == id }); i >= 0 {
		return &Kinds[i]
	}
	return nil
}

// Client is one AI program that may read.
type Client struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Groups []string `json:"groups"` // of tools
	// Local is the user's word that its model runs on this computer. Only
	// then may Real be set, which shows names and addresses as they are.
	Local   bool  `json:"local"`
	Real    bool  `json:"real"`
	Made    int64 `json:"made"`    // Unix ms, as all times here
	Expires int64 `json:"expires"` //
	Used    int64 `json:"used"`    // 0: never
}

// check is what every stored client fulfils.
func (c *Client) check() error {
	k := kind(c.Kind)
	name := strings.TrimSpace(c.Name)
	if !idRe.MatchString(c.ID) || k == nil || name != c.Name || name == "" || len(name) > 60 || clean(name) != name || strings.Contains(name, "\n") {
		return errBad
	}
	if len(c.Groups) == 0 || slices.ContainsFunc(c.Groups, func(g string) bool { return !slices.Contains(Groups, g) }) {
		return errBad
	}
	if slices.Sort(c.Groups); len(slices.Compact(slices.Clone(c.Groups))) != len(c.Groups) {
		return errBad
	}
	if c.Expires <= c.Made || c.Expires-c.Made > maxDays*24*time.Hour.Milliseconds() {
		return errBad
	}
	if c.Local && k.Goes == Leaves || c.Real && !c.Local {
		return errRemote
	}
	return nil
}

type state struct {
	On      bool      `json:"on"`
	Paused  bool      `json:"paused"`
	Key     string    `json:"key"` // of the placeholders, so that they stay the same
	Clients []*Client `json:"clients"`
}

// Store holds the clients. Tokens are files of their own, 0600, one for each
// client: they are in no other file, and in memory only as hashes.
type Store struct {
	dir string
	now func() time.Time

	mu     sync.Mutex
	st     state
	hashes map[[sha256.Size]byte]string // to the client's ID
	saved  map[string]int64             // when Used was last written
}

// Open reads the clients in dir. A client whose token file is missing or
// readable by others stays listed but gets no answer.
func Open(dir string, now func() time.Time) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("mcp: %q must be absolute", dir)
	}
	s := &Store{dir: dir, now: now, hashes: map[[sha256.Size]byte]string{}, saved: map[string]int64{}}
	b, err := os.ReadFile(filepath.Join(dir, stateFile)) // #nosec G304 -- hearthd's own folder
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	if err := json.Unmarshal(b, &s.st); err != nil {
		return nil, fmt.Errorf("mcp: %s: %w", stateFile, err)
	}
	s.st.Clients = slices.DeleteFunc(s.st.Clients, func(c *Client) bool { return c == nil || c.check() != nil })
	for _, c := range s.st.Clients {
		if tok, err := readToken(s.tokenPath(c.ID)); err == nil {
			s.hashes[sha256.Sum256([]byte(tok))] = c.ID
		}
	}
	return s, nil
}

func (s *Store) tokenPath(id string) string { return filepath.Join(s.dir, id+tokenExt) }

func readToken(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || fi.Size() > 256 {
		return "", errors.New("not a private token file")
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a checked name in hearthd's own folder
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if !tokenRe.MatchString(tok) {
		return "", errors.New("not a token")
	}
	return tok, nil
}

// writePrivate replaces a file at once, 0600 in a 0700 folder.
func writePrivate(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil { // #nosec G302 -- a folder needs the x bit
		return err
	}
	f, err := os.CreateTemp(dir, ".new-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// save writes the state; with an error the old one is kept.
func (s *Store) save(next state) error {
	b, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = writePrivate(filepath.Join(s.dir, stateFile), append(b, '\n'))
	}
	if err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	s.st = next
	return nil
}

func (s *Store) copy() state {
	next := s.st
	next.Clients = slices.Clone(s.st.Clients)
	return next
}

func random(prefix string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// Switch turns the server on or off, and pauses it.
func (s *Store) Switch(on, paused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copy()
	next.On, next.Paused = on, on && paused
	if next.Key == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		next.Key = hex.EncodeToString(b)
	}
	return s.save(next)
}

// State is the switch: on and not paused is what makes the server answer.
func (s *Store) State() (on, paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.On, s.st.Paused
}

func (s *Store) key() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Key
}

// List returns copies, the oldest first.
func (s *Store) List() []Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Client, 0, len(s.st.Clients))
	for _, c := range s.st.Clients {
		out = append(out, *c)
	}
	return out
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.st.Clients, func(c *Client) bool { return c.ID == id })
}

// Put makes a client, with a new token, or changes one.
func (s *Store) Put(c Client, isNew bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, i := s.copy(), s.index(c.ID)
	switch {
	case isNew && i >= 0:
		return errExists
	case isNew && len(next.Clients) >= MaxClients:
		return errLimit
	case !isNew && i < 0:
		return errNoClient
	}
	if isNew {
		c.Made, c.Used = s.now().UnixMilli(), 0
	} else {
		c.Made, c.Used, c.Kind = next.Clients[i].Made, next.Clients[i].Used, next.Clients[i].Kind
	}
	if err := c.check(); err != nil {
		return err
	}
	if !isNew {
		next.Clients[i] = &c
		return s.save(next)
	}
	tok := random(tokenPrefix)
	if err := writePrivate(s.tokenPath(c.ID), []byte(tok+"\n")); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	next.Clients = append(next.Clients, &c)
	if err := s.save(next); err != nil {
		_ = os.Remove(s.tokenPath(c.ID))
		return err
	}
	s.hashes[sha256.Sum256([]byte(tok))] = c.ID
	return nil
}

// Revoke ends a client at once, even if a file cannot be changed.
func (s *Store) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return errNoClient
	}
	for h, c := range s.hashes {
		if c == id {
			delete(s.hashes, h)
		}
	}
	err := os.Remove(s.tokenPath(id))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	next := s.copy()
	next.Clients = slices.Delete(next.Clients, i, i+1)
	return errors.Join(err, s.save(next))
}

// Token returns a client's token, for the program that has no other way to
// get it than to be given it.
func (s *Store) Token(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index(id) < 0 {
		return "", errNoClient
	}
	return readToken(s.tokenPath(id))
}

// find returns whose token this is, unless it has run out.
func (s *Store) find(token string) (Client, bool) {
	if !tokenRe.MatchString(token) {
		return Client{}, false
	}
	h := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(s.hashes[h])
	if i < 0 || s.now().UnixMilli() >= s.st.Clients[i].Expires {
		return Client{}, false
	}
	return *s.st.Clients[i], true
}

// used notes that a client was here; the file is written once an hour.
func (s *Store) used(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return
	}
	next, c := s.copy(), *s.st.Clients[i]
	c.Used = s.now().UnixMilli()
	next.Clients[i] = &c
	if c.Used-s.saved[id] < time.Hour.Milliseconds() {
		s.st = next
		return
	}
	if s.save(next) == nil {
		s.saved[id] = c.Used
	}
}
