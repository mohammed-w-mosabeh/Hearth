package homepage

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// Labels that people already have on their containers. Only these names are
// ever looked at: any other label can hold a secret, and so can the widget
// labels of Homepage, which are therefore not among them.
var labelNames = map[string]map[string]string{ // tool -> label -> field
	"hearth":   {"name": "name", "href": "href", "group": "group", "icon": "icon", "description": "description", "hide": "hide", "parent": "parent"},
	"homepage": {"name": "name", "href": "href", "group": "group", "icon": "icon", "description": "description"},
	"homarr":   {"name": "name", "href": "href", "icon": "icon", "description": "description", "hide": "hide"},
	"glance":   {"name": "name", "url": "href", "icon": "icon", "description": "description", "hide": "hide", "id": "id", "parent": "parent"},
}

// Labelled is what the first tool of labelOrder says of a container.
type Labelled struct {
	Tool                                 string
	Name, Href, Group, Icon, Description string
	ID, Parent                           string
	Hide                                 bool
}

var labelOrder = []string{"hearth", "homepage", "homarr", "glance"}

// readLabels takes one tool's labels, never a mixture of two. Homarr's count
// only with both a name and an address, as in Homarr itself.
func readLabels(labels map[string]string) Labelled {
	for _, tool := range labelOrder {
		f := map[string]string{}
		for label, field := range labelNames[tool] {
			if v, ok := labels[tool+"."+label]; ok {
				f[field] = strings.TrimSpace(v)
			}
		}
		if len(f) == 0 {
			continue
		}
		l := Labelled{Tool: tool, Name: short(f["name"], 80), Href: f["href"], Group: short(f["group"], 40), Icon: iconName(f["icon"]),
			Description: short(f["description"], 200), ID: short(f["id"], 80), Parent: short(f["parent"], 80)}
		if v, ok := f["hide"]; ok {
			l.Hide = tool == "homarr" || !slices.Contains([]string{"", "false", "0", "no"}, strings.ToLower(v))
		}
		if tool == "homarr" && !l.Hide && (l.Name == "" || l.Href == "") {
			continue
		}
		if l.Href != "" && ValidLink(l.Href) != nil {
			l.Href = ""
		}
		return l
	}
	return Labelled{}
}

// short is untrusted text cut to n characters, or "" when it is not text.
func short(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		s = string(r[:n])
	}
	if s = strings.TrimSpace(s); !textOK(s, 0, n) {
		return ""
	}
	return s
}

// iconName reads the ways other dashboards name an icon of the public
// collection: "jellyfin.png", "di:jellyfin", "hl-jellyfin", "sh-jellyfin.svg".
// Anything else gives "": Hearth fetches no picture from an address.
func iconName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"di:", "sh:", "hl-", "sh-"} {
		s = strings.TrimPrefix(s, p)
	}
	for _, e := range []string{".png", ".svg", ".webp"} {
		s = strings.TrimSuffix(s, e)
	}
	if strings.HasPrefix(s, "mdi") || strings.HasPrefix(s, "si-") || strings.HasPrefix(s, "si:") || !iconNameRe.MatchString(s) {
		return ""
	}
	return s
}

// infrastructure are images nobody opens in a browser.
var infrastructure = []string{"postgres", "postgresql", "pgvecto-rs", "pgvector", "timescaledb", "mysql", "mariadb", "percona", "redis", "valkey", "keydb", "dragonfly", "mongo", "mongodb",
	"memcached", "rabbitmq", "zookeeper", "kafka", "nats", "etcd", "elasticsearch", "opensearch", "meilisearch", "clickhouse-server", "influxdb", "cassandra", "docker-socket-proxy", "cloudflared", "watchtower"}

// isInfrastructure tells by the image's own name: "docker.io/library/
// postgres:16" is postgres.
func isInfrastructure(image string) bool {
	image, _, _ = strings.Cut(image, "@")
	image = image[strings.LastIndexByte(image, '/')+1:]
	image, _, _ = strings.Cut(image, ":")
	return slices.Contains(infrastructure, strings.ToLower(image))
}

// HandleNew serves GET /api/v1/launcher/new: containers that came since the
// Launcher was last shown and look like something to open. It asks Docker
// only and probes nothing.
func (a *API) HandleNew(s *Suggester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := []Suggestion{}
		all, err := Containers(r.Context(), s.Docker)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"suggestions": out}) // no Docker: nothing new
			return
		}
		tiles, err := a.DB.Tiles(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the services could not be read")
			return
		}
		have := haveOf(tiles)
		var names []string
		by := map[string]Suggestion{}
		for name, c := range all {
			if c.State != "running" {
				continue
			}
			names = append(names, name)
			for _, sg := range suggestContainer(name, c) {
				if !have.has(sg) && by[name].URL == "" {
					by[name] = sg
				}
			}
		}
		slices.Sort(names)
		fresh, err := a.DB.NewContainers(r.Context(), names)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the containers could not be compared")
			return
		}
		for _, n := range fresh {
			if by[n].URL != "" && len(out) < 20 {
				out = append(out, by[n])
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"suggestions": out})
	}
}

// seen remembers the user's answer: these are not suggested again.
func (a *API) seen(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Containers []string `json:"containers"`
	}
	if !readJSON(w, r, &v, "not containers") {
		return
	}
	if len(v.Containers) == 0 || len(v.Containers) > 100 || slices.ContainsFunc(v.Containers, func(n string) bool { return !textOK(n, 1, 255) }) {
		writeError(w, http.StatusBadRequest, "not containers")
		return
	}
	if err := a.DB.SeeContainers(r.Context(), v.Containers); err != nil {
		writeError(w, http.StatusInternalServerError, "it could not be saved")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// rawContainer is what the Launcher reads of Docker's list.
type rawContainer struct {
	ImageID string
	ID      string `json:"Id"`
	Names   []string
	Image   string
	State   string
	Status  string
	Ports   []struct {
		IP          string
		PrivatePort int
		PublicPort  int
		Type        string
	}
	Labels labelSubset
	Mounts []struct{ Type, Source, Destination string }
}

// labelSubset keeps only the labels above, and Compose's project name, while
// Docker's answer is decoded.
type labelSubset map[string]string

func (l *labelSubset) UnmarshalJSON(b []byte) error {
	var all map[string]string
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*l = labelSubset{}
	for k, v := range all {
		tool, rest, _ := strings.Cut(k, ".")
		if _, ok := labelNames[tool][rest]; ok || k == "com.docker.compose.project" {
			(*l)[k] = v
		}
	}
	return nil
}

func listContainers(ctx context.Context, docker DockerLister) ([]rawContainer, error) {
	var list []rawContainer
	err := docker.Call(ctx, "docker.containers.list", map[string]bool{"all": true}, &list)
	return list, err
}
