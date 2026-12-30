package homepage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// More reasons why a service is not up, next to those of net.go.
const (
	failIsTLS       = "is_tls"       // http was spoken to an https port
	failNotTLS      = "not_tls"      // https was spoken to an http port
	failCertExpired = "cert_expired" // the certificate ended, or has not started
	failCertName    = "cert_name"    // it is for another name
	failCertTrust   = "cert_untrusted"
	failCertChanged = "cert_changed" // not the one the user accepted
	failAppError    = "app_error"    // the app answers with an error of its own
)

const (
	checkTimeout = 5 * time.Second
	slowAfter    = 2 * time.Second
	// maxHealthBody is how much of an answer is read before it is dropped.
	maxHealthBody = 64 << 10
	// certWarn is how long before a certificate ends its service warns.
	certWarn = 14 * 24 * time.Hour
)

// answer is what one address did when it was asked.
type answer struct {
	Fail     string // "" when it answered as it should
	Code     int
	Latency  time.Duration
	CertEnd  time.Time
	CertSHA  string // of a certificate that was not trusted
	CertFor  string // the name it was made for
	Redirect string // the other host it sends the browser to
	Body     []byte // of a GET, at most maxHealthBody
	URL      string // after redirects on the same host
}

var errCertChanged = errors.New("not the accepted certificate")

// prober asks addresses, within SECURITY S21 and S27.
type prober struct {
	dialer *Dialer
	roots  *x509.CertPool // nil: the system's
	shared *http.Transport
}

func newProber(d *Dialer, roots *x509.CertPool) *prober {
	p := &prober{dialer: d, roots: roots}
	p.shared = p.transport("")
	return p
}

// transport trusts the system's certificates, or exactly the one with the
// fingerprint pin.
func (p *prober) transport(pin string) *http.Transport {
	conf := &tls.Config{RootCAs: p.roots, MinVersion: tls.VersionTLS12}
	if pin != "" {
		// Not "ignore certificates": the check below replaces the usual one
		// and accepts a single certificate (SECURITY S27).
		conf.InsecureSkipVerify = true // #nosec G402 -- VerifyConnection compares the fingerprint
		conf.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || subtle.ConstantTimeCompare([]byte(fingerprint(cs.PeerCertificates[0])), []byte(pin)) != 1 {
				return errCertChanged
			}
			return nil
		}
	}
	return &http.Transport{
		Proxy:               nil, // never one from the environment
		DialContext:         p.dialer.DialContext,
		TLSClientConfig:     conf,
		TLSHandshakeTimeout: 10 * time.Second, // the request's own limit is shorter or up to 30 s
		DisableCompression:  true,
		// An endless header is cut like an endless body.
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true, // each check connects anew: that is what it is for
	}
}

func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// ask requests one web address: HEAD, then GET where HEAD is not understood,
// or the method given. It follows at most hops redirects and only on the
// same host; another host is named, never asked.
func (p *prober) ask(ctx context.Context, raw, method, pin string, timeout time.Duration, hops int) answer {
	if ValidURL(raw) != nil {
		return answer{Fail: failNotAllowed}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := p.shared
	if pin != "" {
		tr = p.transport(pin)
	}
	first := method
	if first == "" {
		first = http.MethodHead
	}
	a := p.once(ctx, tr, raw, first, hops)
	if method == "" && a.Fail == "" {
		switch a.Code {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusInternalServerError, http.StatusNotImplemented:
			return p.once(ctx, tr, raw, http.MethodGet, hops) // many apps only know GET
		}
	}
	return a
}

func (p *prober) once(ctx context.Context, tr *http.Transport, raw, method string, hops int) answer {
	a := answer{URL: raw}
	client := &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Hostname() != via[0].URL.Hostname() {
			if a.Redirect = req.URL.Host; !textOK(a.Redirect, 1, 253) {
				a.Redirect = "?"
			}
			return http.ErrUseLastResponse
		}
		if len(via) > hops || !isWeb(req.URL.Scheme) || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		a.URL = req.URL.String()
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, method, raw, nil)
	if err != nil {
		a.Fail = failNotAllowed
		return a
	}
	req.Header.Set("User-Agent", "Hearth health check")
	start := time.Now()
	resp, err := client.Do(req)
	a.Latency = time.Since(start)
	if err != nil {
		a.failed(err)
		return a
	}
	defer func() { _ = resp.Body.Close() }()
	a.Code = resp.StatusCode
	a.Body, _ = io.ReadAll(io.LimitReader(resp.Body, maxHealthBody))
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		a.CertEnd = resp.TLS.PeerCertificates[0].NotAfter
	}
	if a.Code == http.StatusBadRequest && strings.HasPrefix(raw, "http:") && saysHTTPS(a.Body) {
		a.Fail = failIsTLS
	}
	return a
}

// saysHTTPS reads what web servers answer to http on an https port.
func saysHTTPS(b []byte) bool {
	b = bytes.ToLower(b)
	return bytes.Contains(b, []byte("https port")) || bytes.Contains(b, []byte("https server")) || bytes.Contains(b, []byte("ssl-enabled server port"))
}

func (a *answer) failed(err error) {
	var bad *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, errCertChanged):
		a.Fail = failCertChanged
	case errors.As(err, &bad):
		a.Fail = failCertTrust
		var invalid x509.CertificateInvalidError
		var name x509.HostnameError
		if errors.As(bad.Err, &name) {
			a.Fail = failCertName
		} else if errors.As(bad.Err, &invalid) && invalid.Reason == x509.Expired {
			a.Fail = failCertExpired
		}
		if len(bad.UnverifiedCertificates) > 0 {
			c := bad.UnverifiedCertificates[0]
			a.CertEnd, a.CertSHA, a.CertFor = c.NotAfter, fingerprint(c), certName(c)
			if now := time.Now(); now.After(c.NotAfter) || now.Before(c.NotBefore) {
				a.Fail = failCertExpired
			}
		}
	case errors.As(err, &record), strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		a.Fail = failNotTLS
	case strings.Contains(err.Error(), "malformed HTTP response \"\\x15\\x03"): // a TLS alert
		a.Fail = failIsTLS
	default:
		a.Fail = failOf(err)
	}
}

// certName is a name the certificate is for: untrusted text.
func certName(c *x509.Certificate) string {
	s := c.Subject.CommonName
	if len(c.DNSNames) > 0 {
		s = c.DNSNames[0]
	} else if len(c.IPAddresses) > 0 {
		s = c.IPAddresses[0].String()
	}
	if s = strings.ToValidUTF8(s, ""); !textOK(s, 1, 120) {
		return ""
	}
	return s
}

// connect checks that a port takes a TCP connection. It connects and closes,
// sending nothing (SECURITY S21h).
func (p *prober) connect(ctx context.Context, host string, port int, timeout time.Duration) answer {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	conn, err := p.dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	a := answer{Latency: time.Since(start)}
	if err != nil {
		a.Fail = failOf(err)
		return a
	}
	_ = conn.Close()
	return a
}

// timeoutOf is a service's time limit for a check.
func timeoutOf(t store.Tile) time.Duration {
	if t.CheckTimeout > 0 {
		return time.Duration(t.CheckTimeout) * time.Second
	}
	return checkTimeout
}

// probe asks one address of a service the way its settings say.
func (p *prober) probe(ctx context.Context, t store.Tile, raw string) answer {
	a, err := store.SplitAddress(raw)
	if err != nil {
		return answer{Fail: failNotAllowed}
	}
	if t.CheckPort > 0 {
		return p.connect(ctx, a.Host, t.CheckPort, timeoutOf(t))
	}
	if !isWeb(a.Scheme) {
		return p.connect(ctx, a.Host, portOf(a), timeoutOf(t))
	}
	if t.CheckPath != "" {
		a.Path = t.CheckPath
	}
	out := p.ask(ctx, a.String(), t.CheckMethod, t.CertSHA, timeoutOf(t), 1)
	if out.Fail == "" && !codeOK(t, out.Code) {
		out.Fail = failAppError
	}
	return out
}

// codeOK tells whether the app's answer is one the user calls fine.
func codeOK(t store.Tile, code int) bool {
	if list, err := parseCodes(t.CheckCodes); err == nil && len(list) > 0 {
		return hasCode(list, code)
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return !t.LoginDown
	}
	return code < 500
}
