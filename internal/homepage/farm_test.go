package homepage

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// farm is a small network without a network: names, and what happens on each
// address. A port nobody set up is refused on a known host and gets no
// answer on an unknown one.
type farm struct {
	mu    sync.Mutex
	names map[string][]string
	alive map[string]bool                     // hosts that refuse closed ports
	ports map[string]func() (net.Conn, error) // "ip:port"
	dials []string
}

func newFarm() *farm {
	return &farm{names: map[string][]string{}, alive: map[string]bool{"127.0.0.1": true}, ports: map[string]func() (net.Conn, error){}}
}

func (f *farm) dialer() *Dialer {
	return &Dialer{
		SelfPort: 7777,
		Lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			var out []netip.Addr
			for _, s := range f.names[host] {
				out = append(out, netip.MustParseAddr(s))
			}
			if out == nil {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return out, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			f.mu.Lock()
			f.dials = append(f.dials, addr)
			open := f.ports[addr]
			host, _, _ := net.SplitHostPort(addr)
			alive := f.alive[host]
			f.mu.Unlock()
			if open != nil {
				return open()
			}
			if alive {
				return nil, dialErr(syscall.ECONNREFUSED)
			}
			return nil, dialErr(syscall.ETIMEDOUT)
		},
	}
}

func dialErr(e syscall.Errno) error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", e)}
}

func (f *farm) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.dials) }

// serve puts srv on addr.
func (f *farm) serve(addr string, srv *httptest.Server) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ports[addr] = func() (net.Conn, error) { return net.Dial("tcp", srv.Listener.Addr().String()) }
	host, _, _ := net.SplitHostPort(addr)
	f.alive[host] = true
}

func (f *farm) fail(addr string, e syscall.Errno) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ports[addr] = func() (net.Conn, error) { return nil, dialErr(e) }
}

func (f *farm) close(addr string) { f.mu.Lock(); delete(f.ports, addr); f.mu.Unlock() }

type certSpec struct {
	name       string // a DNS name or an IP
	start, end time.Time
}

// newCert makes a self-signed certificate.
func newCert(t *testing.T, s certSpec) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if s.start.IsZero() {
		s.start = s.end.Add(-90 * 24 * time.Hour)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: s.name},
		NotBefore: s.start, NotAfter: s.end, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	if ip := net.ParseIP(s.name); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{s.name}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, cert
}

func plainServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func secureServer(t *testing.T, s certSpec, h http.HandlerFunc) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	pair, cert := newCert(t, s)
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = quietLog()
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, cert
}

func trust(certs ...*x509.Certificate) *x509.CertPool {
	p := x509.NewCertPool()
	for _, c := range certs {
		p.AddCert(c)
	}
	return p
}

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<title>Hello</title>")) }

func code(n int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(n) }
}

func farmChecker(f *farm, cfg CheckerConfig, roots *x509.CertPool) *Checker {
	cfg.Dialer = f.dialer()
	if cfg.Log == nil {
		cfg.Log = quiet()
	}
	if cfg.Network == nil {
		cfg.Network = func() (string, bool) { return "net", true }
	}
	c := NewChecker(cfg)
	c.prober = newProber(cfg.Dialer, roots)
	return c
}
