package homepage

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Found is what Hearth learned about an address the user typed: the form,
// filled in. Nothing is saved.
type Found struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Title    string `json:"title,omitempty"`
	App      string `json:"app,omitempty"` // a program Hearth knows
	Icon     string `json:"icon"`
	IconData string `json:"icon_data,omitempty"` // data: URI of the app's own icon, when it has one
	Status   Status `json:"status"`
	HostID   int64  `json:"host_id,omitempty"`  // a host it already has
	HostName string `json:"host_name"`          // that one's name, or the one it would get
	Existing string `json:"existing,omitempty"` // a service that already has this address
	CertFor  string `json:"cert_for,omitempty"` // of a certificate that is not trusted
	CertSHA  string `json:"cert_sha,omitempty"` // its fingerprint

	ownMime string
	ownIcon []byte
}

// Candidates turns what a user types into the addresses worth trying:
// "nas.local", "192.168.1.20:3000", "[::1]:80/x" or a whole link. The first
// is the best guess when none answers.
func Candidates(typed string) ([]string, error) {
	s := strings.TrimSpace(typed)
	if strings.Contains(s, "://") {
		if err := ValidLink(s); err != nil {
			return nil, err
		}
		return []string{s}, nil
	}
	if ip, err := netip.ParseAddr(s); err == nil && ip.Is6() { // a bare IPv6 address
		s = "[" + s + "]"
	}
	plain, secure := "http://"+s, "https://"+s
	if err := ValidLink(plain); err != nil {
		return nil, err
	}
	a, err := store.SplitAddress(plain)
	if err != nil {
		return nil, errors.New("not an address")
	}
	if strings.HasPrefix(a.Path, "/") && strings.Contains(s[:strings.Index(s, "/")], ":") && a.Port == 0 { // "javascript:/x", "mailto:/x"
		return nil, errors.New("not an address")
	}
	if a.Port == 443 || a.Port == 8443 || a.Port == 9443 {
		return []string{secure, plain}, nil
	}
	return []string{plain, secure}, nil
}

// Look asks the address once per scheme it could mean and fills in the form.
func (c *Checker) Look(ctx context.Context, typed string) (Found, error) {
	urls, err := Candidates(typed)
	if err != nil {
		return Found{}, err
	}
	answers := make([]answer, len(urls))
	done := make(chan int, len(urls))
	for i, u := range urls {
		go func() {
			answers[i] = c.lookOne(ctx, u)
			done <- i
		}()
	}
	for range urls {
		<-done
	}
	best := 0
	for i, a := range answers {
		if r, b := lookRank(a), lookRank(answers[best]); r > b || r == b && r == 5 && strings.HasPrefix(urls[i], "https:") {
			best = i
		}
	}
	a := answers[best]
	f := Found{URL: urls[best]}
	// "http://nas/" that sends to "https://nas/": save where it ends up, but
	// not the path of a login page.
	if from, err1 := store.SplitAddress(f.URL); err1 == nil && a.URL != "" {
		if to, err2 := store.SplitAddress(a.URL); err2 == nil && (to.Scheme != from.Scheme || to.Port != from.Port) {
			to.Path = from.Path
			f.URL = to.String()
		}
	}
	if a.Fail == "" && a.Code >= 500 {
		a.Fail = failAppError
	}
	f.Status = statusOf(store.Tile{}, f.URL, a, time.Now())
	f.CertFor, f.CertSHA = a.CertFor, a.CertSHA
	addr, err := store.SplitAddress(f.URL)
	if err != nil {
		return Found{}, err
	}
	f.Title = pageTitle(a.Body)
	switch known := appOf(f.Title); {
	case known != nil:
		f.App, f.Name, f.Icon = known.key, known.name, "builtin:"+known.icon
	case f.Title != "" && a.Code < 400:
		f.Name = f.Title
	}
	if f.Name == "" {
		f.Name = addr.Host
		if addr.Port != 0 {
			f.Name = net.JoinHostPort(addr.Host, strconv.Itoa(addr.Port))
		}
	}
	if a.Code < 400 && a.Fail == "" && a.URL != "" && isWeb(addr.Scheme) {
		if mime, data := c.prober.ownIcon(ctx, a.URL, a.Body); data != nil {
			f.ownMime, f.ownIcon = mime, data
		}
	}
	return f, nil
}

func (c *Checker) lookOne(ctx context.Context, raw string) answer {
	a, err := store.SplitAddress(raw)
	if err != nil {
		return answer{Fail: failNotAllowed}
	}
	if !isWeb(a.Scheme) {
		return c.prober.connect(ctx, a.Host, portOf(a), checkTimeout)
	}
	return c.prober.ask(ctx, raw, "GET", "", checkTimeout, 3)
}

// lookRank orders what two schemes on one address did: a page beats a page
// with a certificate problem, which beats any other answer.
func lookRank(a answer) int {
	switch a.Fail {
	case "":
		if a.Code < 400 {
			return 5
		}
		return 4
	case failCertExpired, failCertName, failCertTrust:
		return 3
	case failBadAnswer:
		return 2
	case failIsTLS, failNotTLS, failRefused:
		return 1
	}
	return 0
}
