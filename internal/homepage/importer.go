package homepage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Importer reads the files of other dashboards (docs/specs/plus.md C8). A
// file becomes a plan, which the user looks through; nothing is saved before
// they apply it. Keys found in a file stay in the plan, in memory, and go
// from there to the key file: the page is told their names only.
type Importer struct {
	API    *API
	Docker DockerLister

	mu   sync.Mutex
	plan *importPlan
}

const (
	importAge     = 15 * time.Minute
	maxImportFile = 1 << 20
	maxImport     = 2000 // items of one plan
	maxNotes      = 500
)

// importFile is one file as the user chose it.
type importFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// importItem is one service in a plan.
type importItem struct {
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	More        []string `json:"more,omitempty"`
	Description string   `json:"description,omitempty"`
	Group       string   `json:"group,omitempty"`
	IconName    string   `json:"icon_name,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Container   string   `json:"container,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Pin         int      `json:"pin,omitempty"`
	SameTab     bool     `json:"same_tab,omitempty"`
	NoCheck     bool     `json:"no_check,omitempty"`
	CheckPath   string   `json:"check_path,omitempty"`
	Bookmark    bool     `json:"bookmark,omitempty"`
	Card        *Card    `json:"card,omitempty"`
	KeyNames    []string `json:"keys,omitempty"` // found in the file
	Exists      bool     `json:"exists,omitempty"`

	keys map[string]string
}

// importNote names one thing of the file that has no equal here, or that the
// user has to do.
type importNote struct {
	Where string `json:"where"`
	What  string `json:"what"` // a code the page has words for
	Name  string `json:"name,omitempty"`
}

const (
	noteWidget   = "widget"    // Name: a widget Hearth has no card for
	noteExtra    = "extra"     // Name: a second widget; a tile has one card
	noteKeyEnv   = "key_env"   // Name: the variable the key is in
	noteKeyOther = "key_other" // Name: the widget; Hearth's card wants another kind of key
	noteNoURL    = "no_url"
	noteBadURL   = "bad_url"
	noteEnvURL   = "env_url"  // the address is in a variable
	noteLinkKey  = "link_key" // a key was in the link and is left out
	noteDeep     = "deep"     // a group inside a group inside a group
	noteOption   = "option"   // Name: an option without an equal
	noteRemote   = "remote"   // Name: a Docker server that is not this machine
	noteIcon     = "icon"     // Name: an icon Hearth cannot fetch
	noteFile     = "file"     // a file Hearth does not know
	noteField    = "field"    // Name: a field of a custom widget that is not a number
	noteMany     = "many"     // more than Hearth takes
)

type importLook struct {
	Search  string     `json:"search,omitempty"`
	Clock   bool       `json:"clock,omitempty"`
	Weather *api.Place `json:"weather,omitempty"`
}

type importPlan struct {
	ID     string             `json:"id"`
	Source string             `json:"source"`
	Items  []*importItem      `json:"items"`
	Layout api.LauncherLayout `json:"layout"`
	Look   importLook         `json:"look"`
	Notes  []importNote       `json:"notes"`

	until   time.Time
	servers map[string]bool // Homepage's Docker servers: true is this machine
}

func (p *importPlan) note(where, what, name string) {
	n := importNote{Where: short(where, 80), What: what, Name: short(name, 80)}
	if len(p.Notes) < maxNotes && !slices.Contains(p.Notes, n) {
		p.Notes = append(p.Notes, n)
	}
}

// group makes sure a group exists and returns its name here. A name that is
// another group's already gets a number.
func (p *importPlan) group(name, page, parent string) string {
	name = short(name, 40)
	if name == "" {
		return ""
	}
	want := name
	for n := 2; ; n++ {
		i := slices.IndexFunc(p.Layout.Groups, func(g api.LauncherGroup) bool { return g.Name == name })
		if i < 0 {
			p.Layout.Groups = append(p.Layout.Groups, api.LauncherGroup{Name: name, Page: page, Parent: parent})
			return name
		}
		if p.Layout.Groups[i].Parent == parent {
			return name
		}
		name = short(want, 36) + " " + strconv.Itoa(n)
	}
}

func (p *importPlan) page(name string) string {
	if name = short(name, 40); name != "" && !slices.Contains(p.Layout.Pages, name) {
		p.Layout.Pages = append(p.Layout.Pages, name)
	}
	return name
}

// add takes one item, or notes why not.
func (p *importPlan) add(it *importItem) bool {
	it.Name, it.Description = short(it.Name, 80), short(it.Description, 200)
	if it.Name == "" {
		it.Name = short(hostOf(it.URL), 80)
	}
	switch {
	case len(p.Items) >= maxImport:
		p.note("", noteMany, strconv.Itoa(maxImport))
		return false
	case it.URL == "":
		p.note(it.Name, noteNoURL, "")
		return false
	case strings.Contains(it.URL, "{{"):
		p.note(it.Name, noteEnvURL, envName(it.URL))
		return false
	case !strings.Contains(it.URL, "://"):
		it.URL = "http://" + strings.TrimPrefix(it.URL, "//")
	}
	if it.Name == "" {
		it.Name = short(hostOf(it.URL), 80) // now that it is a whole address
	}
	if ValidLink(it.URL) != nil {
		p.note(it.Name, noteBadURL, "")
		return false
	}
	if c := CleanLink(it.URL); c != it.URL {
		p.note(it.Name, noteLinkKey, "")
		it.URL = c
	}
	if it.Icon == "" {
		if a := appOf(it.Name); a != nil {
			it.Icon = "builtin:" + a.icon
		}
	}
	for k := range it.keys {
		it.KeyNames = append(it.KeyNames, k)
	}
	slices.Sort(it.KeyNames)
	p.Items = append(p.Items, it)
	return true
}

func hostOf(raw string) string {
	a, err := store.SplitAddress(raw)
	if err != nil {
		return ""
	}
	return a.Host
}

// icon reads an icon's name, and notes one that is a file or an address.
func (p *importPlan) icon(where, s string) string {
	if s == "" {
		return ""
	}
	n := iconName(s)
	if n == "" {
		p.note(where, noteIcon, path.Base(s))
	}
	return n
}

// options notes the settings of m that nothing here reads.
func (p *importPlan) options(where string, m *yval, known ...string) {
	for _, k := range m.keys {
		if !slices.Contains(known, k) && m.m[k].kind != 0 {
			p.note(where, noteOption, k)
		}
	}
}

// envName is the variable in "{{HOMEPAGE_VAR_X}}".
func envName(s string) string {
	_, s, _ = strings.Cut(s, "{{")
	s, _, _ = strings.Cut(s, "}}")
	return strings.TrimSpace(s)
}

func newPlan() *importPlan {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return &importPlan{ID: hex.EncodeToString(b), Items: []*importItem{}, Notes: []importNote{}, until: time.Now().Add(importAge),
		Layout: api.LauncherLayout{Pages: []string{}, Groups: []api.LauncherGroup{}}, servers: map[string]bool{}}
}

// readFiles makes a plan of the files of one dashboard.
func readFiles(files []importFile) (*importPlan, error) {
	p := newPlan()
	parsed := map[string]*yval{} // Homepage's, by their role
	for _, f := range files {
		name := strings.ToLower(path.Base(strings.ReplaceAll(f.Name, `\`, "/")))
		text := strings.TrimSpace(strings.TrimPrefix(f.Text, "\ufeff"))
		if len(text) > 200 && strings.Contains(strings.ToUpper(text[:200]), "NETSCAPE-BOOKMARK") || strings.HasPrefix(strings.ToUpper(text), "<!DOCTYPE NETSCAPE-BOOKMARK") {
			p.Source = "bookmarks"
			p.readBookmarks(text)
			continue
		}
		if strings.HasPrefix(text, "[") && strings.HasSuffix(name, ".json") {
			if err := p.readHeimdall(text); err != nil {
				return nil, err
			}
			p.Source = "heimdall"
			continue
		}
		v, err := readYAML([]byte(text))
		if err != nil {
			return nil, errors.New(short(path.Base(f.Name), 60) + ": " + err.Error())
		}
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
		switch {
		case v.kind == 'm' && v.at("sections").kind == 'l':
			p.Source = "dashy"
			p.readDashy(v)
		case v.kind == 'm' && v.at("services").kind == 'l':
			p.Source = "homer"
			p.readHomer(v)
		case slices.Contains([]string{"services", "bookmarks", "settings", "widgets", "docker"}, base):
			parsed[base] = v
		case v.kind == 'l': // Homepage's lists, under another name
			if role := listRole(v); parsed[role] == nil {
				parsed[role] = v
			}
		case v.kind == 0:
		default:
			p.note(name, noteFile, "")
		}
	}
	if len(parsed) > 0 {
		p.Source = "homepage"
		p.readHomepage(parsed)
	}
	if p.Source == "" {
		return nil, errors.New("these are not files of Homepage, Dashy, Homer or Heimdall, nor a browser's bookmarks")
	}
	p.finish()
	return p, nil
}

// finish drops groups and pages that stayed empty, and keeps the limits of a
// layout.
func (p *importPlan) finish() {
	used := map[string]bool{}
	for _, it := range p.Items {
		used[it.Group] = true
	}
	for _, g := range p.Layout.Groups {
		if used[g.Name] && g.Parent != "" {
			used[g.Parent] = true
		}
	}
	p.Layout.Groups = slices.DeleteFunc(p.Layout.Groups, func(g api.LauncherGroup) bool { return !used[g.Name] })
	pages := map[string]bool{}
	for _, g := range p.Layout.Groups {
		pages[g.Page] = true
	}
	p.Layout.Pages = slices.DeleteFunc(p.Layout.Pages, func(n string) bool { return !pages[n] })
}

func (a *API) registerImport(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	if a.Import == nil {
		return
	}
	a.Import.API = a
	mux.HandleFunc("GET /api/v1/launcher/import", a.Import.found)
	mux.HandleFunc("POST /api/v1/launcher/import", a.Import.read)
	mux.HandleFunc("POST /api/v1/launcher/import/{plan}", a.Import.apply)
	mux.HandleFunc("DELETE /api/v1/launcher/import/{plan}", a.Import.cancel)
}

// dashboards are the programs whose folder Hearth can read by itself: where
// their files are inside the container, by image.
var dashboards = []struct {
	app, image, dir string
	files           []string
}{
	{"homepage", "homepage", "/app/config", []string{"services.yaml", "bookmarks.yaml", "settings.yaml", "widgets.yaml", "docker.yaml"}},
	{"dashy", "dashy", "/app/user-data", []string{"conf.yml"}},
	{"homer", "homer", "/www/assets", []string{"config.yml"}},
}

type foundDashboard struct {
	Container string   `json:"container"`
	App       string   `json:"app"`
	Files     []string `json:"files"`

	dir string
}

// folders finds dashboards among this machine's containers whose files the
// user can read. The browser never names a path: it gets the container's
// name and sends it back.
func (im *Importer) folders(ctx context.Context) []foundDashboard {
	out := []foundDashboard{}
	if im.Docker == nil {
		return out
	}
	list, err := listContainers(ctx, im.Docker)
	if err != nil {
		return out
	}
	for _, c := range list {
		if len(c.Names) == 0 {
			continue
		}
		image, _, _ := strings.Cut(c.Image[strings.LastIndexByte(c.Image, '/')+1:], ":")
		for _, d := range dashboards {
			if image != d.image {
				continue
			}
			for _, m := range c.Mounts {
				if m.Type != "bind" || path.Clean(m.Destination) != d.dir {
					continue
				}
				f := foundDashboard{Container: strings.TrimPrefix(c.Names[0], "/"), App: d.app, dir: m.Source}
				for _, name := range d.files {
					if _, err := readUnder(m.Source, name); err == nil {
						f.Files = append(f.Files, name)
					}
				}
				if len(f.Files) > 0 {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// readUnder reads a plain file in dir; a link cannot lead out of it.
func readUnder(dir, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxImportFile {
		return "", errors.New("not a plain file")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxImportFile))
	return string(b), err
}

func (im *Importer) found(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"found": im.folders(r.Context())})
}

func (im *Importer) read(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Files     []importFile `json:"files"`
		Container string       `json:"container"`
	}
	if !readJSON(w, r, &v, "the files could not be read") {
		return
	}
	if v.Container != "" {
		for _, f := range im.folders(r.Context()) {
			if f.Container == v.Container {
				v.Files = nil
				for _, name := range f.Files {
					if text, err := readUnder(f.dir, name); err == nil {
						v.Files = append(v.Files, importFile{name, text})
					}
				}
			}
		}
	}
	if len(v.Files) == 0 || len(v.Files) > 10 {
		writeError(w, http.StatusBadRequest, "choose 1 to 10 files")
		return
	}
	p, err := readFiles(v.Files)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tiles, err := im.API.DB.Tiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return
	}
	have := map[string]bool{}
	for _, t := range tiles {
		for _, u := range t.URLs {
			have[sameLink(u)] = true
		}
	}
	for _, it := range p.Items {
		it.Exists = have[sameLink(it.URL)]
		have[sameLink(it.URL)] = true // twice in the file is once here
	}
	im.mu.Lock()
	im.plan = p
	im.mu.Unlock()
	writeJSON(w, http.StatusOK, p)
}

func sameLink(u string) string { return strings.TrimRight(strings.ToLower(u), "/") }

func (im *Importer) take(id string) *importPlan {
	im.mu.Lock()
	defer im.mu.Unlock()
	p := im.plan
	if p == nil || p.ID != id || time.Now().After(p.until) {
		return nil
	}
	im.plan = nil
	return p
}

func (im *Importer) cancel(w http.ResponseWriter, r *http.Request) {
	im.take(r.PathValue("plan"))
	w.WriteHeader(http.StatusNoContent)
}

// apply saves the ticked items of a plan, its groups and its keys.
func (im *Importer) apply(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Items []int `json:"items"`
		Icons bool  `json:"icons"` // fetch the icons from the public collection
	}
	if !readJSON(w, r, &v, "not a choice") {
		return
	}
	p := im.take(r.PathValue("plan"))
	if p == nil {
		writeError(w, http.StatusConflict, "this preview is no longer there; read the files again")
		return
	}
	a, ctx := im.API, r.Context()
	tiles, err := a.DB.Tiles(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return
	}
	type failed struct {
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	out := struct {
		Added  int      `json:"added"`
		Failed []failed `json:"failed"`
		NoIcon int      `json:"no_icon"`
	}{Failed: []failed{}}
	pins, room := map[int]bool{}, MaxServices-len(tiles)
	for _, t := range tiles {
		pins[t.Pin] = true
	}
	var groups []string
	for _, i := range slices.Compact(slices.Sorted(slices.Values(v.Items))) {
		if i < 0 || i >= len(p.Items) {
			continue
		}
		it := p.Items[i]
		if room == 0 {
			out.Failed = append(out.Failed, failed{it.Name, "at most " + strconv.Itoa(MaxServices) + " services"})
			continue
		}
		t := it.tile()
		if pins[t.Pin] {
			t.Pin = 0
		}
		if v.Icons && it.IconName != "" && a.Icons != nil {
			if mime, data, err := a.Icons.icon(ctx, it.IconName); err == nil {
				if icon, err := a.keepIcon(ctx, mime, data); err == nil {
					t.Icon = icon
				}
			} else {
				out.NoIcon++
			}
		}
		err := Validate(ctx, a.DB, &t)
		var id int64
		if err == nil {
			if id, err = a.DB.CreateTile(ctx, t); err != nil {
				err = errors.New("it could not be saved")
			}
		}
		if err != nil {
			out.Failed = append(out.Failed, failed{it.Name, err.Error()})
			continue
		}
		if t.Pin > 0 {
			pins[t.Pin] = true
		}
		out.Added++
		room--
		groups = append(groups, t.Group)
		if len(it.keys) > 0 && a.Cards != nil {
			t.URLs = append([]string{t.URL}, t.MoreURLs...)
			if err := a.Cards.Keys.Set(id, keyOrigin(a.Cards, t), it.keys); err != nil {
				out.Failed = append(out.Failed, failed{it.Name, "its key could not be saved"})
			}
		}
	}
	if err := a.addGroups(ctx, p.Layout, groups); err != nil {
		out.Failed = append(out.Failed, failed{"", "the groups could not be saved"})
	}
	a.changed(ctx)
	writeJSON(w, http.StatusOK, out)
}

func (it *importItem) tile() store.Tile {
	t := store.Tile{Name: it.Name, URL: it.URL, MoreURLs: it.More, Description: it.Description, Group: it.Group, Icon: it.Icon, Container: it.Container,
		Tags: it.Tags, Pin: it.Pin, SameTab: it.SameTab, HealthCheck: !it.NoCheck && !it.Bookmark, CheckPath: it.CheckPath}
	if it.Card != nil {
		t.Card, _ = json.Marshal(it.Card)
	}
	return t
}

// addGroups adds the used groups of a plan to the layout, behind what is
// there. A group that exists stays where the user put it.
func (a *API) addGroups(ctx context.Context, from api.LauncherLayout, used []string) error {
	cur := api.LauncherLayout{}
	raw, ok, err := a.DB.Setting(ctx, store.LayoutKey)
	if err != nil {
		return err
	}
	if ok {
		if err := json.Unmarshal(raw, &cur); err != nil {
			return err
		}
	}
	has := func(name string) *api.LauncherGroup {
		if i := slices.IndexFunc(cur.Groups, func(g api.LauncherGroup) bool { return g.Name == name }); i >= 0 {
			return &cur.Groups[i]
		}
		return nil
	}
	want := map[string]bool{}
	for _, g := range from.Groups {
		if slices.Contains(used, g.Name) {
			want[g.Name], want[g.Parent] = true, true
		}
	}
	for _, g := range from.Groups {
		if !want[g.Name] || has(g.Name) != nil {
			continue
		}
		if g.Page != "" && !slices.Contains(cur.Pages, g.Page) {
			if len(cur.Pages) == 0 { // what is on the only page so far keeps its place
				if len(cur.Groups) > 0 {
					cur.Pages = append(cur.Pages, "Main")
				}
			}
			cur.Pages = append(cur.Pages, g.Page)
		}
		if up := has(g.Parent); g.Parent != "" && (up == nil || up.Parent != "" || up.Page != g.Page) {
			g.Parent = ""
		}
		cur.Groups = append(cur.Groups, g)
	}
	if cur.Pages == nil {
		cur.Pages = []string{}
	}
	if cur.Groups == nil {
		cur.Groups = []api.LauncherGroup{}
	}
	if raw, err = json.Marshal(cur); err != nil {
		return err
	}
	if err := api.ValidateSetting(store.LayoutKey, raw); err != nil {
		return err
	}
	return a.DB.SaveLayout(ctx, raw, nil)
}
