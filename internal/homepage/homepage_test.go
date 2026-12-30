package homepage

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func TestValidURL(t *testing.T) {
	for s, ok := range map[string]bool{
		"http://192.168.1.10:8080/": true, "https://nas.local/admin?x=1": true, "http://[::1]:3000": true,
		"": false, "ftp://x": false, "javascript:alert(1)": false, "http://": false, "http://u:p@host/": false,
		"http://host/ a": false, "http://host:99999/": false, "//host/": false, "http://host/\n": false,
		"http://" + strings.Repeat("a", 2050): false,
	} {
		if err := ValidURL(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func quietLog() *log.Logger { return log.New(io.Discard, "", 0) }

type hub struct {
	mu    sync.Mutex
	subs  int
	msgs  []string
	watch chan struct{}
}

func (h *hub) Publish(_ string, v any) error {
	b, _ := json.Marshal(v)
	h.mu.Lock()
	h.msgs = append(h.msgs, string(b))
	h.mu.Unlock()
	return nil
}
func (h *hub) Subscribers(string) int       { h.mu.Lock(); defer h.mu.Unlock(); return h.subs }
func (h *hub) Watch(string) <-chan struct{} { return h.watch }
func (h *hub) set(n int)                    { h.mu.Lock(); h.subs = n; h.mu.Unlock(); h.watch <- struct{}{} }
func (h *hub) count() int                   { h.mu.Lock(); defer h.mu.Unlock(); return len(h.msgs) }
func (h *hub) last() string                 { h.mu.Lock(); defer h.mu.Unlock(); return h.msgs[len(h.msgs)-1] }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func FuzzValidURL(f *testing.F) {
	for _, s := range []string{"http://127.0.0.1:8080/", "https://nas.lan", "javascript:alert(1)", "http://u:p@h/", "http://h:99999/", "file:///etc/passwd", "//h/x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidURL(s) != nil {
			return
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || len(s) > 2048 ||
			strings.ContainsAny(s, " \t\n\r\x00") {
			t.Fatalf("accepted %q", s)
		}
	})
}
