package homepage

import (
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// One reader per dashboard. The formats are from each project's own
// documentation and examples (docs/plus/DECISIONS.md, R4).

// --- Homepage ---

// listRole tells Homepage's services from its bookmarks: a bookmark is a
// list of one map, a service a map.
func listRole(v *yval) string {
	for _, g := range v.list {
		for _, k := range g.keys {
			for _, it := range g.m[k].list {
				for _, n := range it.keys {
					if it.m[n].kind == 'l' && len(it.m[n].list) == 1 && it.m[n].list[0].at("abbr").kind+it.m[n].list[0].at("href").kind > 0 {
						return "bookmarks"
					}
				}
			}
		}
	}
	return "services"
}

func (p *importPlan) readHomepage(files map[string]*yval) {
	if d := files["docker"]; d != nil {
		for _, name := range d.keys {
			p.servers[name] = d.m[name].at("socket").kind == 's'
			if !p.servers[name] {
				p.note(name, noteRemote, name)
			}
		}
	}
	type style struct {
		page      string
		collapsed bool
	}
	styles := map[string]style{}
	var tabs []string
	var order []string
	if s := files["settings"]; s != nil {
		var each func(k string, v *yval)
		each = func(k string, v *yval) {
			st := style{page: v.str("tab"), collapsed: v.yes("initiallyCollapsed")}
			styles[k] = st
			order = append(order, k)
			if st.page != "" {
				tabs = append(tabs, st.page)
			}
			for _, x := range v.keys { // groups inside groups have their layout inside too
				if v.m[x].kind == 'm' {
					each(x, v.m[x])
				}
			}
		}
		l := s.at("layout")
		for _, k := range l.keys {
			each(k, l.m[k])
		}
		for _, x := range l.list { // the older form: a list of single maps
			for _, k := range x.keys {
				each(k, x.m[k])
			}
		}
		p.options("settings.yaml", s, "layout", "title", "description", "startUrl", "theme", "color", "language", "headerStyle", "target", "hideVersion", "disableUpdateCheck", "providers", "statusStyle", "useEqualHeights", "fiveColumns", "maxGroupColumns", "disableIndexing", "disableCollapse", "groupsInitiallyCollapsed", "iconStyle", "cardBlur", "favicon", "showStats", "hideErrors", "base", "logpath", "instanceName")
	}
	hasTabs := len(tabs) > 0
	if hasTabs {
		p.page("Main")
		for _, t := range tabs {
			for _, one := range strings.Split(t, ",") { // a group can be on several tabs; here on its first
				p.page(one)
				break
			}
		}
	}
	pageOf := func(group string) string {
		if !hasTabs {
			return ""
		}
		first, _, more := strings.Cut(styles[group].page, ",")
		if more {
			p.note(group, noteOption, "tab")
		}
		if first = short(first, 40); first == "" {
			return "Main"
		}
		return first
	}
	sameTab := files["settings"] != nil && files["settings"].str("target") == "_self"

	// Homepage shows groups in the layout's order.
	first := func(v *yval) []string {
		var names []string
		for _, g := range v.list {
			names = append(names, g.keys...)
		}
		slices.SortStableFunc(names, func(a, b string) int { return rankIn(order, a) - rankIn(order, b) })
		return names
	}
	find := func(v *yval, name string) *yval {
		for _, g := range v.list {
			if x, ok := g.m[name]; ok {
				return x
			}
		}
		return nothing
	}
	if s := files["services"]; s != nil {
		if s.kind != 'l' && s.kind != 0 {
			p.note("services.yaml", noteFile, "")
		}
		for _, name := range first(s) {
			p.homepageGroup(name, find(s, name), pageOf(name), "", 0, sameTab)
		}
	}
	if b := files["bookmarks"]; b != nil {
		for _, name := range first(b) {
			g := p.group(name, pageOf(name), "")
			for _, x := range find(b, name).list {
				for _, n := range x.keys {
					m := x.m[n]
					if m.kind == 'l' && len(m.list) > 0 {
						m = m.list[0]
					}
					p.add(&importItem{Name: n, URL: m.str("href"), Description: m.str("description"), Group: g, IconName: p.icon(n, m.str("icon")), SameTab: sameTab, Bookmark: true})
				}
			}
		}
	}
	for i := range p.Layout.Groups {
		p.Layout.Groups[i].Collapsed = styles[p.Layout.Groups[i].Name].collapsed
	}
	if w := files["widgets"]; w != nil {
		for _, x := range w.list {
			for _, k := range x.keys {
				p.homepageLook(k, x.m[k])
			}
		}
	}
}

func rankIn(order []string, s string) int {
	if i := slices.Index(order, s); i >= 0 {
		return i
	}
	return len(order)
}

func (p *importPlan) homepageGroup(name string, v *yval, page, parent string, depth int, sameTab bool) {
	if depth > 1 {
		p.note(name, noteDeep, parent) // its services go to the group around it
	} else {
		parent = p.group(name, page, parent)
	}
	for _, x := range v.list {
		for _, n := range x.keys {
			m := x.m[n]
			if m.kind == 'l' {
				if depth > 5 {
					p.note(n, noteDeep, parent)
					continue
				}
				p.homepageGroup(n, m, page, parent, depth+1, sameTab)
				continue
			}
			p.homepageService(n, m, parent, sameTab)
		}
	}
}

func (p *importPlan) homepageService(name string, m *yval, group string, sameTab bool) {
	it := &importItem{Name: name, URL: m.str("href"), Description: m.str("description"), Group: group, IconName: p.icon(name, m.str("icon")), SameTab: sameTab}
	if t := m.str("target"); t != "" {
		it.SameTab = t == "_self"
	}
	if c := m.str("container"); c != "" {
		if server := m.str("server"); server == "" || p.servers[server] {
			it.Container = c
			if _, err := parseContainer(c); err != nil {
				it.Container = ""
			}
		} else {
			p.note(name, noteRemote, server)
		}
	}
	widgets := m.at("widgets").list
	if w := m.at("widget"); w.kind == 'm' {
		widgets = append([]*yval{w}, widgets...)
	}
	for _, w := range widgets {
		kind := w.str("type")
		if it.Card != nil {
			p.note(name, noteExtra, kind)
			continue
		}
		p.homepageWidget(it, w)
	}
	if it.URL == "" && it.Card != nil && it.Card.URL != "" {
		it.URL, it.Card.URL = it.Card.URL, ""
	}
	if mon := m.str("siteMonitor"); mon != "" && it.URL != "" {
		a, errA := store.SplitAddress(it.URL)
		b, errB := store.SplitAddress(mon)
		if errA == nil && errB == nil && Origin(mon) == Origin(it.URL) {
			if b.Path != a.Path && b.Path != "" && !secretName.MatchString(b.Path) {
				it.CheckPath = b.Path
			}
		} else {
			p.note(name, noteOption, "siteMonitor")
		}
	}
	p.options(name, m, "href", "description", "icon", "target", "container", "server", "widget", "widgets", "siteMonitor", "ping", "id", "weight", "showStats", "statusStyle", "name")
	p.add(it)
}

func parseContainer(s string) (string, error) {
	if !containerRe.MatchString(s) {
		return "", errors.New("not a container name")
	}
	return s, nil
}

var containerRe = lazyre.New(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func (p *importPlan) homepageLook(kind string, v *yval) {
	switch kind {
	case "datetime":
		p.Look.Clock = true
	case "search":
		if u := searchEngines[strings.ToLower(v.str("provider"))]; u != "" {
			p.Look.Search = u
		} else if u := v.str("url"); strings.HasPrefix(u, "http") && !strings.Contains(u, "%") && ValidURL(u) == nil {
			p.Look.Search = u + "%s"
		} else {
			p.note("widgets.yaml", noteWidget, "search: "+v.str("provider"))
		}
	case "openmeteo":
		lat, err1 := strconv.ParseFloat(v.str("latitude"), 64)
		lon, err2 := strconv.ParseFloat(v.str("longitude"), 64)
		name := short(v.str("label"), 80)
		if name == "" {
			name = v.str("latitude") + ", " + v.str("longitude")
		}
		if err1 != nil || err2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			p.note("widgets.yaml", noteWidget, kind)
			return
		}
		p.Look.Weather = &api.Place{Name: name, Lat: lat, Lon: lon, Fahrenheit: v.str("units") == "imperial"}
	default:
		p.note("widgets.yaml", noteWidget, kind)
	}
}

var searchEngines = map[string]string{
	"duckduckgo": "https://duckduckgo.com/?q=%s", "google": "https://www.google.com/search?q=%s", "bing": "https://www.bing.com/search?q=%s",
	"brave": "https://search.brave.com/search?q=%s", "baidu": "https://www.baidu.com/s?wd=%s", "startpage": "https://www.startpage.com/sp/search?query=%s",
}

// widgetCards maps another dashboard's name of an app to Hearth's card and
// its settings to the card's inputs. Homepage and Homer share most names.
var widgetCards = map[string]struct {
	app    string
	inputs map[string]string // their name -> ours
}{
	"adguard":        {"adguard", map[string]string{"username": "user", "password": "password"}},
	"adguardhome":    {"adguard", map[string]string{"username": "user", "password": "password"}},
	"audiobookshelf": {"audiobookshelf", map[string]string{"key": "key"}},
	"caddy":          {"caddy", nil},
	"freshrss":       {"freshrss", map[string]string{"username": "user", "password": "password"}},
	"gitea":          {"gitea", map[string]string{"key": "key"}},
	"forgejo":        {"forgejo", map[string]string{"key": "key", "apikey": "key"}},
	"gotify":         {"gotify", map[string]string{"key": "key", "apikey": "key"}},
	"grafana":        {"grafana", map[string]string{"key": "key"}},
	"homeassistant":  {"homeassistant", map[string]string{"key": "key", "apikey": "key"}},
	"immich":         {"immich", map[string]string{"key": "key", "apikey": "key"}},
	"jellyfin":       {"jellyfin", map[string]string{"key": "key", "apikey": "key"}},
	"karakeep":       {"karakeep", map[string]string{"key": "key"}},
	"hoarder":        {"karakeep", map[string]string{"key": "key"}},
	"linkwarden":     {"linkwarden", map[string]string{"key": "key"}},
	"navidrome":      {"navidrome", map[string]string{"user": "user"}},
	"netdata":        {"netdata", nil},
	"nextcloud":      {"nextcloud", map[string]string{"key": "key"}},
	"npm":            {"npm", map[string]string{"username": "user", "password": "password"}},
	"ntfy":           {"ntfy", nil},
	"paperlessngx":   {"paperless", map[string]string{"key": "key", "apikey": "key"}},
	"paperlessng":    {"paperless", map[string]string{"key": "key", "apikey": "key"}},
	"pihole":         {"pihole", map[string]string{"key": "password", "apikey": "password"}},
	"plex":           {"plex", map[string]string{"key": "key", "token": "key"}},
	"portainer":      {"portainer", map[string]string{"key": "key", "apikey": "key"}},
	"prometheus":     {"prometheus", nil},
	"prowlarr":       {"prowlarr", map[string]string{"key": "key", "apikey": "key"}},
	"proxmox":        {"proxmox", map[string]string{"username": "user", "password": "key"}},
	"qbittorrent":    {"qbittorrent", map[string]string{"username": "user", "password": "password"}},
	"radarr":         {"radarr", map[string]string{"key": "key", "apikey": "key"}},
	"seerr":          {"seerr", map[string]string{"key": "key"}},
	"overseerr":      {"seerr", map[string]string{"key": "key"}},
	"jellyseerr":     {"seerr", map[string]string{"key": "key"}},
	"sonarr":         {"sonarr", map[string]string{"key": "key", "apikey": "key"}},
	"syncthing":      {"syncthing", map[string]string{"key": "key", "apikey": "key"}},
	"traefik":        {"traefik", map[string]string{"username": "user", "password": "password"}},
	"transmission":   {"transmission", map[string]string{"username": "user", "password": "password"}},
	"truenas":        {"truenas", map[string]string{"key": "key"}},
	"uptimekuma":     {"uptimekuma", map[string]string{"slug": "slug"}},
}

// widget fills it.Card from an app's settings under another dashboard's
// names, and notes what is missing.
func (p *importPlan) widget(it *importItem, kind, addr string, get func(string) string) {
	w, ok := widgetCards[strings.ToLower(kind)]
	if !ok {
		p.note(it.Name, noteWidget, kind)
		return
	}
	all, err := loadCards()
	if err != nil || all[w.app] == nil {
		return
	}
	card := &Card{App: w.app, Inputs: map[string]string{}}
	if strings.Contains(addr, "{{") {
		p.note(it.Name, noteEnvURL, envName(addr))
		addr = ""
	}
	if addr = strings.TrimRight(addr, "/"); addr != "" && ValidURL(addr) == nil && (it.URL == "" || Origin(addr) != Origin(it.URL)) {
		card.URL = CleanLink(addr)
	}
	it.keys = map[string]string{}
	missing := false
	for _, in := range all[w.app].Inputs {
		v := ""
		for theirs, ours := range w.inputs {
			if ours == in.ID && get(theirs) != "" {
				v = get(theirs)
			}
		}
		switch {
		case strings.Contains(v, "{{"):
			p.note(it.Name, noteKeyEnv, envName(v))
		case v == "":
			missing = missing || !in.Opt
		case in.Secret:
			if validKey(v) == nil {
				it.keys[in.ID] = v
			}
		default:
			card.Inputs[in.ID] = short(v, 200)
		}
	}
	if missing {
		p.note(it.Name, noteKeyOther, kind)
	}
	it.Card = card
}

func (p *importPlan) homepageWidget(it *importItem, w *yval) {
	kind := w.str("type")
	if kind == "customapi" {
		p.customWidget(it, w)
		return
	}
	p.widget(it, kind, w.str("url"), w.str)
}

var customFormats = map[string]string{"": "", "number": "number", "float": "number", "percent": "percent", "bytes": "bytes", "bbytes": "bytes", "bitrate": "bitrate", "bibitrate": "bitrate",
	"byterate": "bitrate", "bibyterate": "bitrate", "duration": "duration", "date": "date", "relativeDate": "date"}

// customWidget turns Homepage's "customapi" into a custom card.
func (p *importPlan) customWidget(it *importItem, w *yval) {
	a, err := store.SplitAddress(w.str("url"))
	if err != nil || !isWeb(a.Scheme) || strings.Contains(w.str("url"), "{{") || w.str("method") != "" && !strings.EqualFold(w.str("method"), http.MethodGet) {
		p.note(it.Name, noteWidget, "customapi")
		return
	}
	card := &Card{App: cardCustom, Path: a.Path}
	if clean := CleanLink(w.str("url")); clean != w.str("url") {
		p.note(it.Name, noteLinkKey, "")
		if c, err := store.SplitAddress(clean); err == nil {
			card.Path = c.Path
		}
	}
	if card.Path == "" || card.Path[0] != '/' {
		card.Path = "/" + card.Path
	}
	card.Path, _, _ = strings.Cut(card.Path, "#")
	if it.URL == "" || Origin(w.str("url")) != Origin(it.URL) {
		a.Path = "/"
		card.URL = a.String()
	}
	it.keys = map[string]string{}
	head := w.at("headers")
	set := func(name, v string) {
		name = http.CanonicalHeaderKey(name)
		if !headerNameRe.MatchString(name) || fixedHeaders[name] || len(card.Headers) == maxCardHeader {
			p.note(it.Name, noteOption, name)
			return
		}
		card.Headers = append(card.Headers, name)
		if strings.Contains(v, "{{") {
			p.note(it.Name, noteKeyEnv, envName(v))
		} else if validKey(v) == nil {
			it.keys[name] = v
		}
	}
	for _, k := range head.keys {
		set(k, head.str(k))
	}
	if user := w.str("username"); user != "" {
		set("Authorization", "Basic "+user+":"+w.str("password"))
	}
	maps := w.at("mappings").list
	for _, m := range maps {
		f, ok := customFormats[m.str("format")]
		field := fieldPath(m.at("field"))
		label := short(m.str("label"), 40)
		op := ""
		if m.str("format") == "size" {
			ok, op = true, opCount
		}
		if _, err := parsePath(field); err != nil || !ok || label == "" || m.at("remap").kind != 0 {
			p.note(it.Name, noteField, label)
			continue
		}
		if len(card.Fields) == maxFields {
			p.note(it.Name, noteField, label)
			continue
		}
		cf := CardField{Label: label, Path: field, Format: f, Op: op}
		if s, err := strconv.ParseFloat(m.str("scale"), 64); err == nil {
			cf.Scale = s
		} else if m.str("scale") != "" {
			p.note(it.Name, noteOption, "scale")
		}
		card.Fields = append(card.Fields, cf)
	}
	b, _ := json.Marshal(card)
	if _, err := ParseCard(b); err != nil {
		it.keys = nil
		p.note(it.Name, noteWidget, "customapi")
		return
	}
	it.Card = card
}

// fieldPath reads both of Homepage's forms: "a.b.0.c" and {a: {b: c}}.
func fieldPath(v *yval) string {
	var parts []string
	for v.kind == 'm' && len(v.keys) == 1 && len(parts) < maxSteps {
		parts = append(parts, v.keys[0])
		v = v.m[v.keys[0]]
	}
	parts = append(parts, strings.Split(v.s, ".")...)
	var b strings.Builder
	for _, s := range parts {
		if _, err := strconv.Atoi(s); err == nil {
			b.WriteString("[" + s + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s)
	}
	return b.String()
}

// --- Dashy ---

func (p *importPlan) readDashy(v *yval) {
	conf := v.at("appConfig")
	noCheck := conf.at("statusCheck").kind == 0 || !conf.yes("statusCheck")
	sameTab := conf.str("defaultOpeningMethod") == "sametab"
	if w := conf.at("webSearch"); w.kind == 'm' {
		if u := searchEngines[strings.ToLower(w.str("searchEngine"))]; u != "" {
			p.Look.Search = u
		} else if w.str("searchEngine") != "" {
			p.note("webSearch", noteOption, w.str("searchEngine"))
		}
		p.options("webSearch", w, "searchEngine", "disableWebSearch", "openingMethod")
	}
	p.options("appConfig", conf, "theme", "layout", "iconSize", "language", "statusCheck", "statusCheckInterval", "defaultOpeningMethod", "webSearch", "startingView", "disableUpdateChecks", "cssThemes",
		"enableFontAwesome", "enableMaterialDesignIcons", "faviconApi", "hideComponents", "colCount", "showSplashScreen", "preventWriteToDisk", "preventLocalSave", "disableConfiguration", "enableServiceWorker", "disableContextMenu", "enableMultiTasking", "allowConfigEdit", "routingMode", "disableSmartSort", "enableErrorReporting", "sentryDsn")
	for _, x := range v.at("pageInfo").at("navLinks").list {
		p.add(&importItem{Name: x.str("title"), URL: x.str("path"), Group: p.group("Links", "", ""), Bookmark: true})
	}
	for _, x := range v.at("pages").list {
		p.note(x.str("name"), noteFile, x.str("path"))
	}
	for _, s := range v.at("sections").list {
		name := s.str("name")
		g := p.group(name, "", "")
		if g != "" && s.at("displayData").yes("collapsed") {
			p.Layout.Groups[slices.IndexFunc(p.Layout.Groups, func(x api.LauncherGroup) bool { return x.Name == g })].Collapsed = true
		}
		for _, w := range s.at("widgets").list {
			p.note(name, noteWidget, w.str("type"))
		}
		p.options(name, s, "name", "icon", "displayData", "widgets", "items", "filteredItems")
		for _, x := range s.at("items").list {
			if subs := x.at("subItems").list; len(subs) > 0 {
				inner := p.group(x.str("title"), "", g)
				for _, y := range subs {
					p.dashyItem(y, inner, noCheck, sameTab)
				}
				if x.str("url") == "" {
					continue
				}
			}
			p.dashyItem(x, g, noCheck, sameTab)
		}
	}
}

func (p *importPlan) dashyItem(x *yval, group string, noCheck, sameTab bool) {
	name := x.str("title")
	it := &importItem{Name: name, URL: x.str("url"), Description: x.str("description"), Group: group, SameTab: sameTab, NoCheck: noCheck}
	if ic := x.str("icon"); ic != "" && ic != "favicon" && ic != "generative" {
		it.IconName = p.icon(name, ic)
	}
	if it.Description == "" {
		it.Description = x.str("provider")
	}
	switch t := x.str("target"); t {
	case "":
	case "sametab":
		it.SameTab = true
	case "newtab":
		it.SameTab = false
	default:
		p.note(name, noteOption, "target: "+t)
	}
	if x.at("statusCheck").kind != 0 {
		it.NoCheck = !x.yes("statusCheck")
	}
	if u := x.str("statusCheckUrl"); u != "" {
		if b, err := store.SplitAddress(u); err == nil && Origin(u) == Origin(it.URL) && !secretName.MatchString(b.Path) {
			it.CheckPath = b.Path
		} else {
			p.note(name, noteOption, "statusCheckUrl")
		}
	}
	if n, err := strconv.Atoi(x.str("hotkey")); err == nil && n >= 1 && n <= 9 {
		it.Pin = n
	}
	for _, t := range x.at("tags").list {
		if s := short(t.s, 30); s != "" && len(it.Tags) < maxTags {
			it.Tags = append(it.Tags, s)
		}
	}
	p.options(name, x, "title", "url", "description", "icon", "provider", "target", "statusCheck", "statusCheckUrl", "hotkey", "tags", "subItems", "id", "color", "backgroundColor")
	p.add(it)
}

// --- Homer ---

func (p *importPlan) readHomer(v *yval) {
	p.options("config.yml", v, "title", "subtitle", "documentTitle", "logo", "icon", "header", "navbar", "footer", "columns", "connectivityCheck", "hotkey", "theme", "stylesheet", "colors", "defaults", "links", "services", "proxy")
	for _, x := range v.at("links").list {
		if strings.HasPrefix(x.str("url"), "#") {
			p.note(x.str("name"), noteFile, x.str("url"))
			continue
		}
		p.add(&importItem{Name: x.str("name"), URL: x.str("url"), Group: p.group("Links", "", ""), Bookmark: true, SameTab: x.str("target") != "_blank"})
	}
	for _, s := range v.at("services").list {
		g := p.group(s.str("name"), "", "")
		for _, x := range s.at("items").list {
			name := x.str("name")
			it := &importItem{Name: name, URL: x.str("url"), Description: x.str("subtitle"), Group: g, SameTab: x.str("target") != "_blank"}
			if logo := x.str("logo"); logo != "" {
				it.IconName = iconName(logo[strings.LastIndexByte(logo, '/')+1:])
				if it.IconName == "" {
					p.note(name, noteIcon, logo)
				}
			}
			for _, t := range append(strings.Split(x.str("tag"), ","), strings.Fields(x.str("keywords"))...) {
				if t = short(t, 30); t != "" && len(it.Tags) < maxTags && !slices.Contains(it.Tags, t) {
					it.Tags = append(it.Tags, t)
				}
			}
			if kind := x.str("type"); kind != "" && kind != "Generic" && kind != "Ping" {
				p.widget(it, kind, x.str("endpoint"), x.str)
			}
			p.options(name, x, "name", "url", "subtitle", "logo", "icon", "tag", "tagstyle", "keywords", "target", "type", "endpoint", "apikey", "username", "password", "token", "background", "class", "method", "legacyApi", "slug", "quick", "updateInterval", "successCodes", "subtitle")
			p.add(it)
		}
	}
}

// --- Heimdall ---

func (p *importPlan) readHeimdall(text string) error {
	var rows []struct {
		Title          string   `json:"title"`
		URL            string   `json:"url"`
		Description    any      `json:"description"`
		AppDescription string   `json:"appdescription"`
		Tags           []string `json:"tags"`
	}
	if json.Unmarshal([]byte(text), &rows) != nil || len(rows) == 0 {
		return errors.New("not Heimdall's export")
	}
	for _, r := range rows {
		it := &importItem{Name: r.Title, URL: r.URL}
		// Of an app with live numbers, "description" holds its settings and its key.
		if s, ok := r.Description.(string); ok && s != "" {
			if strings.HasPrefix(strings.TrimSpace(s), "{") {
				p.note(r.Title, noteWidget, "enhanced")
			} else {
				it.Description = s
			}
		}
		if it.Description == "" && len([]rune(r.AppDescription)) <= 200 {
			it.Description = r.AppDescription
		}
		for i, t := range r.Tags {
			if i == 0 {
				it.Group = p.group(t, "", "")
			} else if t = short(t, 30); t != "" && len(it.Tags) < maxTags {
				it.Tags = append(it.Tags, t)
			}
		}
		p.add(it)
	}
	return nil
}

// --- a browser's bookmarks ---

var bookmarkRe = lazyre.New(`(?is)<h3([^>]*)>(.*?)</h3>|<a\s([^>]*)>(.*?)</a>|<dl|</dl`)

// readBookmarks reads the format every browser exports. It was never HTML
// that nests properly, so the folders are followed by their <DL> marks.
func (p *importPlan) readBookmarks(text string) {
	var path []string // the open folders; "" is the file itself or a browser's own bar
	next := ""
	for _, m := range bookmarkRe.FindAllStringSubmatch(text, -1) {
		tag := strings.ToLower(m[0][:min(4, len(m[0]))])
		switch {
		case strings.HasPrefix(tag, "<h3"):
			next = short(plainHTML(m[2]), 40)
			if low := strings.ToLower(m[1]); strings.Contains(low, "personal_toolbar_folder") || strings.Contains(low, "unfiled_bookmarks_folder") {
				next = ""
			}
		case strings.HasPrefix(tag, "<dl"):
			path = append(path, next)
			next = ""
			if len(path) > 200 {
				return
			}
		case strings.HasPrefix(tag, "</dl"):
			if len(path) > 0 {
				path = path[:len(path)-1]
			}
		default:
			u := ""
			for _, a := range attrRe.FindAllStringSubmatch(m[3], 20) {
				if strings.EqualFold(a[1], "href") {
					u = html.UnescapeString(strings.Trim(a[2], `"'`))
				}
			}
			name := short(plainHTML(m[4]), 80)
			low := strings.ToLower(u)
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				p.note(name, noteBadURL, "")
				continue
			}
			var open []string
			for _, f := range path {
				if f != "" {
					open = append(open, f)
				}
			}
			g := ""
			if len(open) > 0 {
				g = p.group(open[0], "", "")
			}
			if len(open) > 1 {
				g = p.group(open[1], "", g)
			}
			if len(open) > 2 {
				p.note(strings.Join(open, " / "), noteDeep, g)
			}
			p.add(&importItem{Name: name, URL: u, Group: g, Bookmark: true})
		}
	}
}

var tagRe = lazyre.New(`<[^>]*>`)

func plainHTML(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, " "))), " ")
}
