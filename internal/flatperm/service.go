package flatperm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// DB is what this package keeps.
type DB interface {
	FlatpakRights(ctx context.Context) (map[string]store.FlatpakRights, error)
	PutFlatpakRights(ctx context.Context, r store.FlatpakRights) error
	DeleteFlatpakRights(ctx context.Context, app string) error
	AddFlatpakChange(ctx context.Context, c store.FlatpakChange) (int64, error)
	DropFlatpakChange(ctx context.Context, id int64) error
	FlatpakChanges(ctx context.Context) ([]store.FlatpakChange, error)
	UndoneFlatpakChange(ctx context.Context, id, at int64) error
}

// Config of the service.
type Config struct {
	Reader
	DB     DB
	Bus    func(ctx context.Context) (Bus, error) // the session bus
	Run    func(ctx context.Context, j pkgs.Job) (string, error)
	Exe    string // hearthd itself
	Dir    string // Hearth's own folder for requests
	Notify func(ctx context.Context, summary, body, severity string)
	Log    *slog.Logger
	Now    func() time.Time
}

// Service is hearthd's side.
type Service struct {
	c  Config
	mu sync.Mutex // one reading or change of what is stored at a time

	noDocs atomic.Int64 // the documents portal is not asked before, unix ms

	tmu    sync.Mutex
	gained []Item // for Home, as of the last look
}

// New makes the service.
func New(c Config) *Service {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.System == "" {
		c.System = "/var/lib/flatpak"
	}
	if c.Extra == "" {
		c.Extra = "/etc/flatpak/installations.d"
	}
	return &Service{c: c}
}

// What is what a change was about.
type What struct {
	Do    string `json:"do"` // set or reset
	Right *Right `json:"right,omitempty"`
	Want  string `json:"want,omitempty"`
}

// Change is one change, as the page lists it.
type Change struct {
	ID     int64  `json:"id"`
	App    string `json:"app"`
	At     int64  `json:"at"`
	What   What   `json:"what"`
	Undone int64  `json:"undone,omitempty"`
	// Undo: what it left is still there, so it can be undone now.
	Undo bool `json:"undo"`

	steps []step
}

// View is the page.
type View struct {
	Available bool `json:"available"` // Flatpak is installed
	// Portal: the session's permission store answered.
	Portal  bool     `json:"portal"`
	Apps    []App    `json:"apps"`
	Changes []Change `json:"changes"`
	Reaches []string `json:"reaches"`
	Out     []string `json:"out_rules"`
	Some    []string `json:"some_rules"`
	// More are rights that can be given to an app that never asked.
	More []Right `json:"more"`
}

// more is a closed list: the page never sends a folder.
var more = func() []Right {
	out := []Right{}
	for _, r := range [][2]string{
		{KindFiles, "xdg-download"}, {KindFiles, "xdg-documents"}, {KindFiles, "xdg-pictures"}, {KindFiles, "xdg-music"}, {KindFiles, "xdg-videos"},
		{KindFiles, "xdg-desktop"}, {KindFiles, "/media"}, {KindFiles, "/run/media"}, {KindFiles, "/mnt"}, {KindFiles, "home"}, {KindFiles, "host"},
		{KindShared, "network"}, {KindSockets, "pulseaudio"}, {KindSockets, "wayland"}, {KindSockets, "x11"}, {KindSockets, "ssh-auth"}, {KindSockets, "cups"},
		{KindSockets, "pcsc"}, {KindDevices, "dri"}, {KindDevices, "input"}, {KindDevices, "usb"}, {KindDevices, "kvm"}, {KindDevices, "all"}, {KindFeatures, "bluetooth"},
	} {
		group := GroupFiles
		if r[0] != KindFiles {
			group = known[r[0]][r[1]].group
		}
		out = append(out, Right{ID: r[0] + ":" + r[1], Kind: r[0], Key: r[1], Group: group, Mode: ModeOff, From: FromApp})
	}
	return out
}()

type now struct {
	apps    []App
	places  Places
	answers answers
	docs    []document
}

// look reads everything, and notices rights that an update added.
func (s *Service) look(ctx context.Context) (*now, error) {
	n := &now{apps: s.c.Apps(), places: s.c.places()}
	if len(n.apps) > 0 {
		if b, err := s.c.Bus(ctx); err != nil {
			s.c.Log.Debug("flatpak rights: session bus", "err", err)
		} else {
			if n.answers, err = askStore(ctx, b); err != nil {
				s.c.Log.Debug("flatpak rights: permission store", "err", err)
			}
			var ids []string
			for _, a := range n.apps {
				if !slices.Contains(ids, a.App) {
					ids = append(ids, a.App)
				}
			}
			if now := s.c.Now().UnixMilli(); now >= s.noDocs.Load() {
				if n.docs, err = askDocs(ctx, b, ids); err != nil {
					s.c.Log.Debug("flatpak rights: documents portal", "err", err)
					if ctx.Err() == nil {
						s.noDocs.Store(now + portalRest.Milliseconds())
					}
				}
			}
			_ = b.Close()
		}
	}
	for i := range n.apps {
		if a := &n.apps[i]; a.mine != nil && len(a.below) > 0 {
			a.judge(n.places, portalRights(a.App, n.answers, n.docs))
		}
	}
	return n, s.compare(ctx, n)
}

// compare keeps what each app asks for, and tells when that grew. The first
// time an app is seen is no news.
func (s *Service) compare(ctx context.Context, n *now) error {
	had, err := s.c.DB.FlatpakRights(ctx)
	if err != nil {
		return err
	}
	items := []Item{}
	seen := map[string]bool{}
	for i := range n.apps {
		a := &n.apps[i]
		seen[a.ID] = true
		if a.Broken && len(a.below) == 0 {
			continue
		}
		own := a.own()
		old, known := had[a.ID]
		var before, open []Right
		if known && (json.Unmarshal([]byte(old.Rights), &before) != nil || json.Unmarshal([]byte(old.Gained), &open) != nil) {
			known = false
		}
		fresh := []Right{}
		if known {
			fresh = gained(before, own)
			// What was gained and is there no more needs no look.
			for _, r := range open {
				i := slices.IndexFunc(own, func(o Right) bool { return o.ID == r.ID && o.on() })
				if i >= 0 && !slices.ContainsFunc(fresh, func(f Right) bool { return f.ID == r.ID }) {
					a.Gained = append(a.Gained, own[i])
				}
			}
			a.Gained = append(a.Gained, fresh...)
		}
		r1, _ := json.Marshal(own)
		r2, _ := json.Marshal(a.Gained)
		if !known || string(r1) != old.Rights || string(r2) != old.Gained {
			if err := s.c.DB.PutFlatpakRights(ctx, store.FlatpakRights{App: a.ID, Rights: string(r1), Gained: string(r2), At: s.c.Now().UnixMilli()}); err != nil {
				return err
			}
		}
		if len(a.Gained) > 0 {
			items = append(items, Item{App: a.ID, Name: a.Name, N: len(a.Gained)})
		}
		if len(fresh) > 0 && s.c.Notify != nil {
			s.c.Notify(ctx, clip(a.Name)+" may do more since its update", "New: "+inWords(fresh)+". Look at it under Flatpak permissions in Hearth.", "warning")
		}
	}
	for id := range had {
		if !seen[id] {
			if err := s.c.DB.DeleteFlatpakRights(ctx, id); err != nil {
				return err
			}
		}
	}
	s.tmu.Lock()
	s.gained = items
	s.tmu.Unlock()
	return nil
}

func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// plain are the words of a notification; the page has its own, translated.
var plain = map[string]string{
	"shared:network": "the network", "sockets:x11": "other windows and what you type", "sockets:pulseaudio": "sound and the microphone",
	"sockets:session-bus": "your whole session", "sockets:system-bus": "the system's services", "sockets:ssh-auth": "your SSH keys", "sockets:gpg-agent": "your GPG keys",
	"devices:all": "all devices, also the camera", "devices:input": "game controllers and other input", "devices:usb": "USB devices",
	"filesystems:home": "all your files", "filesystems:host": "all files", "session:org.freedesktop.Flatpak": "running programs outside its sandbox",
}

func inWords(rights []Right) string {
	var out []string
	for i, r := range rights {
		if i == 4 {
			out = append(out, fmt.Sprintf("%d more", len(rights)-i))
			break
		}
		w := plain[r.ID]
		if w == "" {
			w = clip(r.Key)
		}
		if r.Mode == ModeRead {
			w += " (read only)"
		}
		out = append(out, w)
	}
	return strings.Join(out, ", ")
}

// Item is one app for Home.
type Item struct {
	App  string `json:"app"`
	Name string `json:"name"`
	N    int    `json:"n"`
}

// Attention is what Home shows, from the last look.
func (s *Service) Attention() []Item {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	return append([]Item{}, s.gained...)
}

// View is the page.
func (s *Service) View(ctx context.Context) (*View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.look(ctx)
	if err != nil {
		return nil, err
	}
	ch, err := s.changes(ctx, n)
	if err != nil {
		return nil, err
	}
	_, err = os.Stat("/usr/bin/flatpak")
	return &View{Available: err == nil || len(n.apps) > 0, Portal: n.answers != nil, Apps: n.apps, Changes: ch, Reaches: Reaches, Out: OutRules, Some: SomeRules, More: more}, nil
}

func (s *Service) changes(ctx context.Context, n *now) ([]Change, error) {
	rows, err := s.c.DB.FlatpakChanges(ctx)
	if err != nil {
		return nil, err
	}
	out := []Change{}
	for _, r := range rows {
		c := Change{ID: r.ID, App: r.App, At: r.At, Undone: r.Undone}
		if json.Unmarshal([]byte(r.What), &c.What) != nil || json.Unmarshal([]byte(r.Steps), &c.steps) != nil || !validApp(r.App) {
			continue
		}
		c.Undo = r.Undone == 0 && !slices.ContainsFunc(c.steps, func(st step) bool { return !s.holds(n, r.App, st) })
		out = append(out, c)
	}
	return out, nil
}

// holds says whether things still are as the step left them.
func (s *Service) holds(n *now, app string, st step) bool {
	switch st.Kind {
	case stepFile:
		_, b, err := readKeyfile(filepath.Join(s.c.Mine(), app))
		return err == nil && same(st.After, b)
	case stepPortal:
		return n.answers != nil && slices.Equal(n.answers[st.Key][app], st.Has)
	case stepDocument:
		i := slices.IndexFunc(n.docs, func(d document) bool { return d.id == st.Key })
		if i < 0 { // nobody has it any more, but the portal may still know it
			return true
		}
		return len(n.docs[i].apps[app]) == 0
	}
	return false
}

func same(want *string, have []byte) bool {
	if want == nil || have == nil {
		return want == nil && have == nil
	}
	return *want == string(have)
}

// Every is how often the installations are looked at; reading them again is
// only needed when Flatpak changed something.
const Every = 5 * time.Minute

// Watch looks for rights that an update added.
func (s *Service) Watch(ctx context.Context) {
	last := "never"
	for wait := time.Minute; ; wait = Every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		stamp := ""
		for _, in := range s.c.installs() {
			if st, err := os.Stat(filepath.Join(in.dir, ".changed")); err == nil { // Flatpak touches it after each change
				stamp += in.dir + st.ModTime().String()
			}
		}
		if stamp == last {
			continue
		}
		s.mu.Lock()
		_, err := s.look(ctx)
		s.mu.Unlock()
		if err != nil {
			s.c.Log.Debug("flatpak rights", "err", err)
			continue
		}
		last = stamp
	}
}

// Err is a refusal with a code the page has words for.
type Err struct {
	Status int
	Code   string
}

func (e *Err) Error() string { return e.Code }

var (
	errNoApp   = &Err{http.StatusNotFound, "no_app"}
	errNoRight = &Err{http.StatusBadRequest, "no_right"}
	errSame    = &Err{http.StatusConflict, "same"}
	errChanged = &Err{http.StatusConflict, "changed"}
	errLink    = &Err{http.StatusConflict, "link"}
	errNoStore = &Err{http.StatusServiceUnavailable, "no_store"}
	errWrite   = &Err{http.StatusBadGateway, "write"}
	errFile    = &Err{http.StatusConflict, "file"}
)

func (n *now) app(id string) *App {
	for i := range n.apps {
		if n.apps[i].ID == id {
			return &n.apps[i]
		}
	}
	return nil
}

// draft is a change that is worked out and not made.
type draft struct {
	app   *App
	what  What
	steps []step
	// after is the app as it would be.
	after App
}

// plan works out switching one right.
func (s *Service) plan(ctx context.Context, id, right, want string) (*draft, error) {
	n, err := s.look(ctx)
	if err != nil {
		return nil, err
	}
	a := n.app(id)
	if a == nil || len(a.below) == 0 {
		return nil, errNoApp
	}
	find := func(rs []Right) *Right {
		if i := slices.IndexFunc(rs, func(r Right) bool { return r.ID == right }); i >= 0 {
			r := rs[i]
			return &r
		}
		return nil
	}
	r := find(a.Rights)
	if r == nil {
		r = find(more)
	}
	if r == nil || r.Fixed || !slices.Contains(wants(r.Kind), want) {
		return nil, errNoRight
	}
	if r.Mode == want {
		return nil, errSame
	}
	d := &draft{app: a, what: What{Do: "set", Right: r, Want: want}, after: *a}
	switch r.Kind {
	case KindPortal:
		if n.answers == nil {
			return nil, errNoStore
		}
		d.steps = []step{{Kind: stepPortal, Key: r.Key, Had: n.answers[r.Key][a.App], Has: portalWords(r.Key, want, s.c.Now().Unix())}}
		return d, nil
	case KindDocument:
		i := slices.IndexFunc(n.docs, func(x document) bool { return x.id == r.Key })
		if i < 0 {
			return nil, errNoRight
		}
		d.steps = []step{{Kind: stepDocument, Key: r.Key, Path: n.docs[i].path, Had: n.docs[i].apps[a.App]}}
		return d, nil
	}
	st, k, err := s.fileStep(a, func(k *keyfile) (*keyfile, error) { return edit(a.below, k, r.Kind, r.Key, want) })
	if err != nil {
		return nil, err
	}
	d.steps = []step{st}
	d.after.mine = k
	d.after.judge(n.places, portalRights(a.App, n.answers, n.docs))
	return d, nil
}

// fileStep works out the new content of the app's override.
func (s *Service) fileStep(a *App, change func(*keyfile) (*keyfile, error)) (step, *keyfile, error) {
	k, b, err := readKeyfile(filepath.Join(s.c.Mine(), a.App))
	if err != nil {
		return step{}, nil, errFile
	}
	next, err := change(k)
	if err != nil {
		return step{}, nil, errNoRight
	}
	st := step{Kind: stepFile}
	if b != nil {
		v := string(b)
		st.Before = &v
	}
	if nb := next.bytes(); len(strings.TrimSpace(string(nb))) > 0 {
		v := string(nb)
		st.After = &v
	}
	return st, next, nil
}

// planReset works out going back to the app's own defaults.
func (s *Service) planReset(ctx context.Context, id string) (*draft, error) {
	n, err := s.look(ctx)
	if err != nil {
		return nil, err
	}
	a := n.app(id)
	if a == nil || len(a.below) == 0 {
		return nil, errNoApp
	}
	d := &draft{app: a, what: What{Do: "reset"}, after: *a}
	// A file that cannot be understood can still be taken away.
	b, err := os.ReadFile(filepath.Join(s.c.Mine(), a.App)) // #nosec G304 -- the user's own override, a checked ID
	if err == nil {
		if len(b) > maxFile {
			return nil, errFile
		}
		v := string(b)
		d.steps = append(d.steps, step{Kind: stepFile, Before: &v})
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errFile
	}
	for _, t := range tables {
		if had := n.answers[t.key][a.App]; len(had) > 0 {
			d.steps = append(d.steps, step{Kind: stepPortal, Key: t.key, Had: had})
		}
	}
	if len(d.steps) == 0 {
		return nil, errSame
	}
	d.after.mine = &keyfile{}
	d.after.judge(n.places, nil)
	return d, nil
}

// apply saves what was there, then makes the change.
func (s *Service) apply(ctx context.Context, d *draft) error {
	what, _ := json.Marshal(d.what)
	steps, _ := json.Marshal(d.steps)
	id, err := s.c.DB.AddFlatpakChange(ctx, store.FlatpakChange{App: d.app.App, At: s.c.Now().UnixMilli(), What: string(what), Steps: string(steps)})
	if err != nil {
		return err
	}
	for i, st := range d.steps {
		if err := s.do(ctx, d.app.App, st, false); err != nil {
			// What was done of it goes back, so that it is all or nothing.
			ok := true
			for _, done := range slices.Backward(d.steps[:i]) {
				ok = s.do(ctx, d.app.App, done, true) == nil && ok
			}
			if ok {
				_ = s.c.DB.DropFlatpakChange(ctx, id)
			}
			return err
		}
	}
	return nil
}

// do makes a step, or with back takes it back.
func (s *Service) do(ctx context.Context, app string, st step, back bool) error {
	if st.Kind == stepFile {
		q := request{Data: s.c.Data, App: app, Before: st.Before, After: st.After}
		if back {
			q.Before, q.After = st.After, st.Before
		}
		return s.writeFile(ctx, q)
	}
	b, err := s.c.Bus(ctx)
	if err != nil {
		return errNoStore
	}
	defer func() { _ = b.Close() }()
	words := st.Has
	if back {
		words = st.Had
	}
	if err := put(ctx, b, app, st, words); err != nil {
		s.c.Log.Debug("flatpak rights: portal", "err", err)
		return errNoStore
	}
	return nil
}

func (s *Service) writeFile(ctx context.Context, q request) error {
	if err := os.MkdirAll(s.c.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	file := filepath.Join(s.c.Dir, "request.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(file) }()
	out, err := s.c.Run(ctx, pkgs.Job{Desc: "Flatpak permission", Path: s.c.Exe, Argv: []string{"hearthd", "flatpak-override", file}, Wait: time.Minute})
	if err != nil {
		s.c.Log.Warn("flatpak rights: write", "err", err)
		return errWrite
	}
	switch lastWord(out) {
	case codeOK:
		return nil
	case codeChanged:
		return errChanged
	case codeLink:
		return errLink
	}
	s.c.Log.Warn("flatpak rights: write", "output", out)
	return errWrite
}

// set switches one right.
func (s *Service) set(ctx context.Context, id, right, want string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.plan(ctx, id, right, want)
	if err != nil {
		return err
	}
	return s.apply(ctx, d)
}

func (s *Service) reset(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.planReset(ctx, id)
	if err != nil {
		return err
	}
	return s.apply(ctx, d)
}

// change finds one change that can be undone.
func (s *Service) change(ctx context.Context, id int64) (*Change, error) {
	n, err := s.look(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.changes(ctx, n)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(c Change) bool { return c.ID == id })
	switch {
	case i < 0 || all[i].Undone != 0:
		return nil, errNoRight
	case !all[i].Undo:
		return nil, errChanged
	}
	return &all[i], nil
}

// undo brings back exactly what was there before a change.
func (s *Service) undo(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.change(ctx, id)
	if err != nil {
		return err
	}
	for i, st := range slices.Backward(c.steps) {
		if err := s.do(ctx, c.App, st, true); err != nil {
			for _, done := range c.steps[i+1:] {
				_ = s.do(ctx, c.App, done, false)
			}
			return err
		}
	}
	return s.c.DB.UndoneFlatpakChange(ctx, id, s.c.Now().UnixMilli())
}

// seen marks an app's new rights as looked at.
func (s *Service) seen(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	had, err := s.c.DB.FlatpakRights(ctx)
	if err != nil {
		return err
	}
	r, ok := had[id]
	if !ok {
		return errNoApp
	}
	r.Gained = "[]"
	if err := s.c.DB.PutFlatpakRights(ctx, r); err != nil {
		return err
	}
	s.tmu.Lock()
	s.gained = slices.DeleteFunc(s.gained, func(i Item) bool { return i.App == id })
	s.tmu.Unlock()
	return nil
}

// stop ends all instances of an app.
func (s *Service) stop(ctx context.Context, app string) error {
	if _, err := s.c.Run(ctx, pkgs.Job{Desc: "Stop a Flatpak app", Path: "/usr/bin/flatpak", Argv: []string{"flatpak", "kill", app}, Wait: time.Minute}); err != nil {
		return errWrite
	}
	for range 50 {
		if !s.c.running()[app] {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return errWrite
}
