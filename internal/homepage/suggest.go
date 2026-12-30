package homepage

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Suggestions (SPEC 6, ROADMAP 2.10): published container ports and
// local HTTP listeners, offered as pre-filled forms. Nothing is saved
// from here; the user saves the form. Only computed when asked.

// Suggestion is one service the user might want a tile for.
type Suggestion struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Source    string `json:"source"`              // "label", "container" or "listener"
	Container string `json:"container,omitempty"` // for "label" and "container"
	Process   string `json:"process,omitempty"`   // the listener's program, when it is the user's
	Title     string `json:"title,omitempty"`     // the page's <title>
	// Why it is suggested, for the page to say.
	Port    int    `json:"port,omitempty"`    // the published port
	Tool    string `json:"tool,omitempty"`    // whose label names the address
	Project string `json:"project,omitempty"` // the stack the container belongs to
	// From labels.
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
	Icon        string `json:"icon,omitempty"`      // "builtin:…"
	IconName    string `json:"icon_name,omitempty"` // in the public collection
	Parent      string `json:"parent,omitempty"`    // the container of the app this one helps
}

// DockerLister lists containers (broker.Client).
type DockerLister interface {
	Call(ctx context.Context, method string, params, out any) error
}

// Suggester finds suggestions.
type Suggester struct {
	Docker   DockerLister // nil: no container suggestions
	ProcRoot string       // default /proc
	SelfPort int          // hearthd's own port, never suggested
	// Probe GETs a URL and reports whether it speaks HTTP, and its title.
	Probe func(ctx context.Context, u string) (ok bool, title string)
}

// notHTTP are ports that are almost never a web page; they are not probed.
var notHTTP = map[int]bool{
	22: true, 25: true, 53: true, 110: true, 111: true, 139: true, 143: true, 445: true, 465: true,
	587: true, 631: true, 993: true, 995: true, 1716: true, 3306: true, 5353: true, 5432: true,
	6379: true, 11211: true, 27017: true,
}

// maxProbes bounds the ports probed at once and in all.
const (
	probeWorkers = 8
	maxProbes    = 64
)

// Suggest returns suggestions, minus those whose host and port a service has.
func (s *Suggester) Suggest(ctx context.Context, have haveSet) []Suggestion {
	var cands []Suggestion
	seenPort := map[int]bool{}
	if s.Docker != nil {
		var ports []int
		cands, ports = s.containers(ctx)
		for _, p := range ports {
			seenPort[p] = true // also of a database: its port is no listener to suggest
		}
	}
	for _, l := range s.listeners() {
		if seenPort[l.port] || l.port == s.SelfPort || notHTTP[l.port] {
			continue
		}
		seenPort[l.port] = true
		sg := Suggestion{Name: l.process, Source: "listener", Process: l.process,
			URL: "http://" + net.JoinHostPort(l.host, strconv.Itoa(l.port)) + "/"}
		if sg.Name == "" {
			sg.Name = "Port " + strconv.Itoa(l.port)
		}
		cands = append(cands, sg)
	}
	var out []Suggestion
	for _, c := range cands {
		if !have.has(c) {
			out = append(out, c)
		}
	}
	if len(out) > maxProbes {
		out = out[:maxProbes]
	}
	return s.probeAll(ctx, out)
}

// haveSet holds every service's addresses, whole and as host:port, and the
// containers that services name.
type haveSet map[string]bool

func haveOf(tiles []store.Tile) haveSet {
	h := haveSet{}
	for _, t := range tiles {
		for _, raw := range t.URLs {
			h[sameLink(raw)] = true
			if u, err := url.Parse(raw); err == nil {
				h[hostPort(u)] = true
			}
		}
		if t.Container != "" {
			h["container "+t.Container] = true
		}
	}
	return h
}

// has compares an address from a label whole, as one reverse proxy can hold
// many apps; for a port it is enough that some service opens it.
func (h haveSet) has(s Suggestion) bool {
	if s.Container != "" && h["container "+s.Container] {
		return true
	}
	if s.Source == "label" {
		return h[sameLink(s.URL)]
	}
	u, err := url.Parse(s.URL)
	return err != nil || h[hostPort(u)]
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	host := u.Hostname()
	if host == "localhost" || host == "::1" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return host + ":" + port
}

// probeAll keeps the suggestions that answer HTTP, named by their title.
func (s *Suggester) probeAll(ctx context.Context, in []Suggestion) []Suggestion {
	keep := make([]bool, len(in))
	sem := make(chan struct{}, probeWorkers)
	var wg sync.WaitGroup
	for i := range in {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if in[i].Source == "label" { // its owner wrote the address; it may be anywhere
				keep[i] = true
				return
			}
			ok, title := s.Probe(ctx, in[i].URL)
			keep[i] = ok
			if title != "" {
				in[i].Title = title
				if in[i].Source == "listener" {
					in[i].Name = title
				}
				if app := appOf(title); app != nil {
					in[i].Name, in[i].Icon = app.name, "builtin:"+app.icon
				}
			}
		}()
	}
	wg.Wait()
	out := []Suggestion{}
	for i, sg := range in {
		if keep[i] {
			out = append(out, sg)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := sourceRank[out[i].Source], sourceRank[out[j].Source]; a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

var sourceRank = map[string]int{"label": 0, "container": 1, "listener": 2}

// Containers lists all containers by name.
func Containers(ctx context.Context, docker DockerLister) (map[string]ContainerState, error) {
	if docker == nil {
		return nil, errors.New("no Docker")
	}
	list, err := listContainers(ctx, docker)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ContainerState, len(list))
	for _, c := range list {
		if len(c.Names) == 0 {
			continue
		}
		s := ContainerState{ID: c.ID, State: c.State, Status: c.Status, Image: c.Image, ImageID: c.ImageID, Project: short(c.Labels["com.docker.compose.project"], 80), Labels: readLabels(c.Labels)}
		if strings.Contains(c.Status, "(unhealthy)") {
			s.Health = "unhealthy"
		}
		for _, p := range c.Ports {
			if p.Type == "tcp" {
				s.Ports = append(s.Ports, ContainerPort{IP: p.IP, Private: p.PrivatePort, Public: p.PublicPort})
			}
		}
		out[strings.TrimPrefix(c.Names[0], "/")] = s
	}
	return out, nil
}

// suggestContainer is what one running container offers: the address in its
// labels, else its published ports. A database, and one whose labels say
// "hide", offers nothing.
func suggestContainer(name string, c ContainerState) []Suggestion {
	l := c.Labels
	if l.Hide {
		return nil
	}
	base := Suggestion{Name: name, Source: "container", Container: name, Project: c.Project, Description: l.Description, Group: l.Group, IconName: l.Icon, Parent: l.Parent}
	if l.Name != "" {
		base.Name = l.Name
	}
	if l.Href != "" {
		base.Source, base.Tool, base.URL = "label", l.Tool, l.Href
		if app := appOf(base.Name); app != nil {
			base.Icon = "builtin:" + app.icon
		}
		return []Suggestion{base}
	}
	if isInfrastructure(c.Image) && l.Tool != "hearth" {
		return nil
	}
	var out []Suggestion
	seen := map[int]bool{}
	for _, p := range c.Ports {
		if p.Public == 0 || seen[p.Public] || notHTTP[p.Private] {
			continue
		}
		seen[p.Public] = true
		host := "127.0.0.1"
		if ip := net.ParseIP(p.IP); ip != nil && !ip.IsUnspecified() {
			host = ip.String()
		}
		x := base
		x.Port, x.URL = p.Public, "http://"+net.JoinHostPort(host, strconv.Itoa(p.Public))+"/"
		out = append(out, x)
	}
	return out
}

// containers are the suggestions of all running containers, and every port
// they publish.
func (s *Suggester) containers(ctx context.Context) (out []Suggestion, ports []int) {
	all, err := Containers(ctx, s.Docker)
	if err != nil {
		return nil, nil
	}
	ids := map[string]string{} // a glance.id names a container
	for name, c := range all {
		if c.Labels.ID != "" {
			ids[c.Labels.ID] = name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if all[name].State != "running" {
			continue
		}
		for _, p := range all[name].Ports {
			ports = append(ports, p.Public)
		}
		for _, x := range suggestContainer(name, all[name]) {
			if to, ok := ids[x.Parent]; ok {
				x.Parent = to
			}
			out = append(out, x)
		}
	}
	return out, ports
}

type listener struct {
	host    string
	port    int
	process string
	ip      net.IP // what it really listens on
}

// listeners reads the TCP sockets in LISTEN state from /proc/net/tcp
// and tcp6. Wildcard and loopback listeners are reached on 127.0.0.1
// (or ::1); others on their address.
func (s *Suggester) listeners() []listener {
	root := s.ProcRoot
	if root == "" {
		root = "/proc"
	}
	inodes := map[string]string{} // socket inode -> program, for the user's processes
	if dirs, err := os.ReadDir(root); err == nil {
		for _, d := range dirs {
			if _, err := strconv.Atoi(d.Name()); err != nil {
				continue
			}
			fds, err := os.ReadDir(filepath.Join(root, d.Name(), "fd"))
			if err != nil {
				continue // another user's process
			}
			comm, _ := os.ReadFile(filepath.Join(root, d.Name(), "comm")) // #nosec G304 -- fixed /proc layout, numeric pid
			for _, fd := range fds {
				link, err := os.Readlink(filepath.Join(root, d.Name(), "fd", fd.Name()))
				if ino, ok := strings.CutPrefix(link, "socket:["); err == nil && ok {
					inodes[strings.TrimSuffix(ino, "]")] = strings.TrimSpace(string(comm))
				}
			}
		}
	}
	var out []listener
	seen := map[string]bool{}
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		file, err := os.Open(filepath.Join(root, f)) // #nosec G304 -- fixed /proc paths
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(file)
		sc.Scan() // header
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 10 || fields[3] != "0A" { // 0A: LISTEN
				continue
			}
			ip, port, ok := parseProcAddr(fields[1])
			if !ok {
				continue
			}
			host := ip.String()
			switch {
			case ip.IsUnspecified() || ip.IsLoopback():
				host = "127.0.0.1"
				if ip.To4() == nil && ip.IsLoopback() {
					host = "::1"
				}
			case ip.IsLinkLocalUnicast():
				continue // needs a zone; not worth a tile
			}
			k := ip.String() + ":" + strconv.Itoa(port)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, listener{host: host, port: port, process: inodes[fields[9]], ip: ip})
		}
		_ = file.Close()
	}
	return out
}

// Listeners returns the TCP ports this machine listens on, for Doctor.
func (s *Suggester) Listeners() []Listening {
	var out []Listening
	for _, l := range s.listeners() {
		if ip, ok := netip.AddrFromSlice(l.ip); ok {
			out = append(out, Listening{IP: ip.Unmap(), Port: l.port, Process: l.process})
		}
	}
	return out
}

// parseProcAddr reads "0100007F:1F90" (IPv4) or a 32-hex-digit IPv6
// address: 32-bit words in host (little-endian) order.
func parseProcAddr(s string) (net.IP, int, bool) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil || port == 0 {
		return nil, 0, false
	}
	b, err := hex.DecodeString(a)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, 0, false
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return net.IP(b), int(port), true
}

var titleRe = lazyre.New(`(?is)<title[^>]*>(.*?)</title>`)

// HTTPProbe is the default Probe: one GET, 1.5 s, no redirects followed,
// at most 64 KiB read; any HTTP answer counts.
func HTTPProbe(client *http.Client) func(ctx context.Context, u string) (bool, string) {
	if client == nil {
		client = &http.Client{
			Timeout:       1500 * time.Millisecond,
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: 1500 * time.Millisecond},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return func(ctx context.Context, u string) (bool, string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return false, ""
		}
		req.Header.Set("User-Agent", "Hearth suggestions")
		resp, err := client.Do(req)
		if err != nil {
			return false, ""
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxHealthBody))
		return true, pageTitle(b)
	}
}

// pageTitle is an HTML page's <title> as plain text, at most 80 runes.
func pageTitle(b []byte) string {
	m := titleRe.FindSubmatch(b)
	if m == nil {
		return ""
	}
	s := strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " ")
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) > 80 {
		s = string([]rune(s)[:80])
	}
	if !textOK(s, 1, 80) {
		return ""
	}
	return s
}

// HandleSuggestions serves GET /api/v1/launcher/suggestions.
func (a *API) HandleSuggestions(s *Suggester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		tiles, err := a.DB.Tiles(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "tiles could not be read")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"suggestions": s.Suggest(ctx, haveOf(tiles))})
	}
}
