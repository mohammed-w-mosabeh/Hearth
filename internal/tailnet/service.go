package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// Program and Socket are where Tailscale's packages for Debian put them.
const (
	Program = "/usr/bin/tailscale"
	Socket  = "/run/tailscale/tailscaled.sock"
)

const maxAnswer = 8 << 20

var (
	errAway = errors.New("tailnet: tailscaled does not run")
	errSays = errors.New("tailnet: tailscaled gave no answer Hearth can read")
)

// Settings keeps what the user was told.
type Settings interface {
	Setting(ctx context.Context, key string) (json.RawMessage, bool, error)
	SetSetting(ctx context.Context, key string, value json.RawMessage) error
}

const toldKey = "tailnet.told"

// Config of the service. Empty fields are the real ones.
type Config struct {
	Program, Socket string
	Settings        Settings
	Run             func(ctx context.Context, j pkgs.Job) (string, error)
	Notify          func(ctx context.Context, summary, body, severity string)
	Log             *slog.Logger
	Now             func() time.Time
}

// Service is hearthd's side.
type Service struct {
	c    Config
	http *http.Client

	mu   sync.Mutex
	last []Item // for Home, kept a minute
	at   time.Time
}

// New makes the service.
func New(c Config) *Service {
	if c.Program == "" {
		c.Program = Program
	}
	if c.Socket == "" {
		c.Socket = Socket
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	t := &http.Transport{DisableKeepAlives: true, Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", c.Socket)
	}}
	return &Service{c: c, http: &http.Client{Transport: t, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (s *Service) installed() bool {
	_, err := os.Stat(s.c.Program)
	return err == nil
}

// get asks tailscaled. The path is one of two fixed ones, and both only read.
func (s *Service) get(ctx context.Context, what string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/"+what, nil)
	if err != nil {
		return nil, err
	}
	a, err := s.http.Do(r)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrPermission) {
			return nil, errAway
		}
		return nil, err
	}
	defer func() { _ = a.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(a.Body, maxAnswer+1))
	if err != nil || a.StatusCode != http.StatusOK || len(b) > maxAnswer {
		return nil, errSays
	}
	return b, nil
}

// View asks for the state, and for names of other people only if names is
// set.
func (s *Service) View(ctx context.Context, names bool) *View {
	v := &View{Installed: s.installed(), State: NoDaemon, Devices: []Device{}, Served: []Served{}, Health: []string{}}
	if !v.Installed {
		return v
	}
	b, err := s.get(ctx, "status")
	if errors.Is(err, errAway) {
		return v
	}
	x, ok := status(b, names)
	if err != nil || !ok {
		s.c.Log.Debug("tailnet: status", "err", err)
		v.State = StateOther
		return v
	}
	if b, err = s.get(ctx, "serve-config"); err == nil {
		x.Served, ok = served(b)
	}
	x.ServeUnknown = err != nil || !ok
	return x
}

// Published lists what anybody on the internet can open, for Security. It
// fails when that could not be found out; on is false without Tailscale.
func (s *Service) Published(ctx context.Context) (public []string, on bool, err error) {
	v := s.View(ctx, false)
	if !v.Installed || v.State == NoDaemon {
		return nil, false, nil
	}
	if v.ServeUnknown || v.State == StateOther && v.Version == "" {
		return nil, true, errSays
	}
	for _, x := range v.Served {
		if x.Public {
			public = append(public, x.address())
		}
	}
	return public, true, nil
}

func (x Served) address() string {
	at := net.JoinHostPort(x.Host, strconv.Itoa(x.Port)) + x.Path
	if x.To != "" {
		at += " (" + x.To + ")"
	}
	return at
}

// Netcheck runs "tailscale netcheck", which asks Tailscale's relays from
// here, so only when the user asks.
func (s *Service) Netcheck(ctx context.Context) (*Net, error) {
	if !s.installed() {
		return nil, errAway
	}
	out, err := s.c.Run(ctx, pkgs.Job{Desc: "Hearth: tailscale netcheck", Path: s.c.Program, Argv: []string{"tailscale", "netcheck", "--format=json"},
		Background: true, MaxMemory: 256 << 20, Stop: true, Wait: time.Minute})
	if err != nil {
		return nil, err
	}
	n, ok := netcheck(out)
	if !ok {
		return nil, errSays
	}
	return n, nil
}

// Item needs attention.
type Item struct {
	Kind string `json:"kind"` // public, expires or expired
	N    int    `json:"n,omitempty"`
	At   int64  `json:"at,omitempty"`
}

func (s *Service) items(v *View) []Item {
	out := []Item{}
	n := 0
	for _, x := range v.Served {
		if x.Public {
			n++
		}
	}
	if n > 0 {
		out = append(out, Item{Kind: "public", N: n})
	}
	if v.Me != nil {
		now := s.c.Now()
		switch end := time.UnixMilli(v.Me.Expires); {
		case v.Me.Expired || v.Me.Expires != 0 && !end.After(now):
			out = append(out, Item{Kind: "expired", At: v.Me.Expires})
		case v.Me.Expires != 0 && end.Sub(now) <= Expire:
			out = append(out, Item{Kind: "expires", At: v.Me.Expires})
		}
	}
	return out
}

// Attention is what Home shows.
func (s *Service) Attention(ctx context.Context) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil || s.c.Now().Sub(s.at) > time.Minute {
		s.last, s.at = s.items(s.View(ctx, false)), s.c.Now()
	}
	return s.last
}

// Every is how often Watch looks. It costs one question on a local socket.
const Every = 6 * time.Hour

// Watch tells once about each key that ends within a week.
func (s *Service) Watch(ctx context.Context) {
	for wait := 2 * time.Minute; ; wait = Every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			s.look(ctx)
		}
	}
}

func (s *Service) look(ctx context.Context) {
	for _, i := range s.Attention(ctx) {
		if i.Kind != "expires" && i.Kind != "expired" {
			continue
		}
		mark := i.Kind + " " + strconv.FormatInt(i.At, 10)
		var told string
		if raw, ok, err := s.c.Settings.Setting(ctx, toldKey); err != nil || ok && json.Unmarshal(raw, &told) == nil && told == mark {
			continue
		}
		raw, err := json.Marshal(mark)
		if err != nil || s.c.Settings.SetSetting(ctx, toldKey, raw) != nil {
			continue // rather silent than every six hours
		}
		text := "This computer's Tailscale key ends on " + time.UnixMilli(i.At).In(s.c.Now().Location()).Format("2 January 2006, 15:04") + ". After that it is not in the network until you sign in again."
		if i.Kind == "expired" {
			text = "This computer's Tailscale key has ended. It is not in the network until you sign in again."
		}
		s.c.Notify(ctx, "Tailscale: sign in again soon", text, "warning")
	}
}

// Register adds the routes. None of them changes anything.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/tailnet", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, s.View(r.Context(), r.URL.Query().Get("names") == "1"))
	})
	mux.HandleFunc("GET /api/v1/tailnet/attention", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]any{"items": s.Attention(r.Context())})
	})
	// A POST, since it sends packets to servers on the internet.
	mux.HandleFunc("POST /api/v1/tailnet/netcheck", func(w http.ResponseWriter, r *http.Request) {
		n, err := s.Netcheck(r.Context())
		if err != nil {
			s.c.Log.Debug("tailnet: netcheck", "err", strings.ToValidUTF8(err.Error(), ""))
			reply(w, http.StatusBadGateway, map[string]string{"error": "failed", "code": "failed"})
			return
		}
		reply(w, http.StatusOK, n)
	})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
