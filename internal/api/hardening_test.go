package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The four web UI controls of docs/specs/hissa-tabib.md section 5.4, with
// the requests its Phase 1 acceptance criteria name. Most are covered in
// depth elsewhere in this package; these are the spec's cases, one each.

// 1. Loopback only: the listener is 127.0.0.1, and the machine's other
// addresses do not answer on Hearth's port.
func TestSpecLoopbackOnly(t *testing.T) {
	h := newHarness(t)
	if a, ok := h.s.Addr().(*net.TCPAddr); !ok || !a.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("listening on %v", h.s.Addr())
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip("no interface list:", err)
	}
	tried := 0
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.To4() == nil {
			continue
		}
		tried++
		d := net.Dialer{Timeout: time.Second}
		c, err := d.DialContext(context.Background(), "tcp4", net.JoinHostPort(ipn.IP.String(), fmt.Sprint(h.s.Port())))
		if err == nil {
			_ = c.Close()
			t.Errorf("reachable on the LAN address %s", ipn.IP)
		}
	}
	if tried == 0 {
		t.Log("no non-loopback IPv4 address to try")
	}
}

// 2. Host and Origin: DNS rebinding (Host: evil.example) is refused on
// every request; a state-changing request from another origin is refused.
func TestSpecHostAndOrigin(t *testing.T) {
	h := newHarness(t)
	for _, r := range []req{
		{path: "/api/v1/ping", host: "evil.example", key: h.key},
		{path: "/", host: "evil.example"},
		{method: http.MethodPost, path: "/api/v1/echo", host: "evil.example", origin: h.origin(), key: h.key, body: "x"},
	} {
		if resp := h.do(t, r); resp.code != http.StatusForbidden {
			t.Errorf("Host evil.example %s %s: %d, want 403", r.method, r.path, resp.code)
		}
	}
	resp := h.do(t, req{method: http.MethodPost, path: "/api/v1/echo", origin: "http://evil.example", key: h.key, body: "x"})
	if resp.code != http.StatusForbidden {
		t.Errorf("Origin http://evil.example: %d, want 403", resp.code)
	}
}

// 3. Session token and CSRF. Hearth's session key is a bearer header the
// UI holds in memory (SECURITY S2): no cookie is ever set, so a forged
// cross-site request carries no credential and is refused like any
// request without the key. The key is the CSRF token: a state-changing
// request without a valid one is refused, even from Hearth's own origin.
func TestSpecSessionTokenIsTheCSRFToken(t *testing.T) {
	h := newHarness(t)
	tok, err := os.ReadFile(h.s.cfg.Auth.TokenPath())
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(h.s.cfg.Auth.TokenPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("launch token file mode: %v %v", fi.Mode(), err)
	}
	ex := h.do(t, req{path: "/auth?t=" + strings.TrimSpace(string(tok))})
	if c := ex.hdr.Values("Set-Cookie"); len(c) > 0 {
		t.Fatalf("the exchange sets a cookie: %q", c)
	}
	for name, r := range map[string]req{
		"no key":          {method: http.MethodPost, path: "/api/v1/echo", origin: h.origin(), body: "x"},
		"wrong key":       {method: http.MethodPost, path: "/api/v1/echo", origin: h.origin(), key: strings.Repeat("a", len(h.key)), body: "x"},
		"key in query":    {method: http.MethodPost, path: "/api/v1/echo?k=" + h.key, origin: h.origin(), body: "x"},
		"cross-site form": {method: http.MethodPost, path: "/api/v1/echo", origin: "http://evil.example", body: "x"},
	} {
		if resp := h.do(t, r); resp.code != http.StatusUnauthorized && resp.code != http.StatusForbidden {
			t.Errorf("%s: %d, want 401 or 403", name, resp.code)
		}
	}
	if resp := h.do(t, req{method: http.MethodPost, path: "/api/v1/echo", origin: h.origin(), key: h.key, body: "x"}); resp.code != http.StatusOK {
		t.Errorf("valid key from Hearth's origin: %d", resp.code)
	}
}

// 4. Rate limit on state-changing requests. The confirm dialogs are the
// UI's (web/src/components/ConfirmDialog.svelte, type-to-confirm for high
// impact); Phase 1 adds no destructive or boot-level action to put one on.
func TestSpecRateLimit(t *testing.T) {
	h := newHarness(t)
	limited := false
	for range 200 {
		if h.do(t, req{method: http.MethodPost, path: "/api/v1/echo", origin: h.origin(), key: h.key, body: "x"}).code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("200 POSTs in a burst were never rate limited")
	}
}
