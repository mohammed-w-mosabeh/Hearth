package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/alerts"
	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/homepage"
	"github.com/mohammed-w-mosabeh/hearth/internal/profiles"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const (
	format     = "hearth-settings"
	version    = 2         // 2 added hosts and the Launcher's fields; 1 is still read
	maxFile    = 512 << 10 // under the API's body limit
	maxEntries = 512       // per section
)

// What names a credential is decided in one place (SECURITY S19).
var (
	cleanQuery = homepage.CleanQuery
	cleanURL   = homepage.CleanLink
)

// File is the exported document. It holds only what the user chose: never
// channels (they keep their own file), the session token, history or state.
type File struct {
	Format       string                     `json:"format"`
	Version      int                        `json:"version"`
	Settings     map[string]json.RawMessage `json:"settings"`
	WeeklyReport bool                       `json:"weekly_report"`
	AlertRules   []Rule                     `json:"alert_rules"`
	Hosts        []Host                     `json:"hosts,omitempty"`
	Tiles        []Tile                     `json:"tiles"`
	Profiles     []Profile                  `json:"profiles"`
}

// Rule is an alert rule; rules match by name.
type Rule struct {
	Name      string  `json:"name"`
	Metric    string  `json:"metric"`
	Target    string  `json:"target"`
	Op        string  `json:"op"`
	Threshold float64 `json:"threshold"`
	ForSec    int     `json:"for_s"`
	Severity  string  `json:"severity"`
	Enabled   bool    `json:"enabled"`
	QuietFrom string  `json:"quiet_from"`
	QuietTo   string  `json:"quiet_to"`
}

// Host is a host of the Launcher; hosts match by name. This machine is left
// out: every Hearth has its own.
type Host struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}

// Tile is a service of the Launcher; services match by name. An uploaded
// icon stays behind: Icon is then "", and importing keeps the service's own.
// So does an accepted certificate, which only a click may accept.
type Tile struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Group       string `json:"group"`
	Container   string `json:"container"`
	HealthCheck bool   `json:"health_check"`
	CheckPort   int    `json:"check_port,omitempty"`

	// Since version 2.
	MoreURLs  []string `json:"more_urls,omitempty"`
	Alias     string   `json:"alias,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	SameTab   bool     `json:"same_tab,omitempty"`
	Pin       int      `json:"pin,omitempty"`
	Parent    string   `json:"parent,omitempty"` // the name of the app this one helps
	Paused    bool     `json:"paused,omitempty"`
	Alert     bool     `json:"alert,omitempty"`
	CheckPath string   `json:"check_path,omitempty"`
	Size      string   `json:"size,omitempty"`
	Favourite bool     `json:"favourite,omitempty"`
	Hidden    bool     `json:"hidden,omitempty"`
	// Card is the live card without its keys, which never leave.
	Card         json.RawMessage `json:"card,omitempty"`
	CheckMethod  string          `json:"check_method,omitempty"`
	CheckCodes   string          `json:"check_codes,omitempty"`
	CheckTimeout int             `json:"check_timeout,omitempty"`
	LoginDown    bool            `json:"login_down,omitempty"`
}

// Profile is a profile; profiles match by name. Its game trigger is left
// out on purpose: a file must not arm anything that runs by itself.
type Profile struct {
	Name  string          `json:"name"`
	Items []profiles.Item `json:"items"`
}

func exportIcon(icon string) string {
	if strings.HasPrefix(icon, "upload:") {
		return ""
	}
	return icon
}

func fileRule(r store.AlertRule) Rule {
	return Rule{r.Name, r.Metric, r.Target, r.Op, r.Threshold, r.ForSec, r.Severity, r.Enabled, r.QuietFrom, r.QuietTo}
}

func cleanURLs(list []string) []string {
	out := make([]string, len(list))
	for i, u := range list {
		out[i] = cleanURL(u)
	}
	return out
}

func fileTile(t store.Tile, parent string) Tile {
	path, query, _ := strings.Cut(t.CheckPath, "?")
	if clean, dropped := cleanQuery(query); dropped {
		if path = t.CheckPath[:len(path)]; clean != "" {
			path += "?" + clean
		}
	} else {
		path = t.CheckPath
	}
	return Tile{Name: t.Name, URL: cleanURL(t.URL), Description: t.Description, Icon: exportIcon(t.Icon), Group: t.Group,
		Container: t.Container, HealthCheck: t.HealthCheck, CheckPort: t.CheckPort, MoreURLs: cleanURLs(t.MoreURLs), Alias: t.Alias,
		Tags: t.Tags, SameTab: t.SameTab, Pin: t.Pin, Parent: parent, Paused: t.Paused, Alert: t.Alert, CheckPath: path,
		CheckMethod: t.CheckMethod, CheckCodes: t.CheckCodes, CheckTimeout: t.CheckTimeout, LoginDown: t.LoginDown,
		Size: t.Size, Favourite: t.Favourite, Hidden: t.Hidden, Card: homepage.ExportCard(t.Card)}
}

func tileNames(tiles []store.Tile) map[int64]string {
	out := make(map[int64]string, len(tiles))
	for _, t := range tiles {
		out[t.ID] = t.Name
	}
	return out
}

// Export builds the settings file.
func (m *Manager) Export(ctx context.Context) (File, error) {
	f := File{Format: format, Version: version, Settings: map[string]json.RawMessage{},
		AlertRules: []Rule{}, Tiles: []Tile{}, Profiles: []Profile{}}
	for _, k := range api.SettingKeys() {
		v, ok, err := m.cfg.DB.Setting(ctx, k)
		if err != nil {
			return f, err
		}
		if ok {
			f.Settings[k] = v
		}
	}
	var err error
	if m.cfg.Weekly != nil {
		if f.WeeklyReport, err = m.cfg.Weekly.Enabled(ctx); err != nil {
			return f, err
		}
	}
	rules, err := m.cfg.DB.AlertRules(ctx)
	if err != nil {
		return f, err
	}
	for _, r := range rules {
		f.AlertRules = append(f.AlertRules, fileRule(r))
	}
	tiles, err := m.cfg.DB.Tiles(ctx)
	if err != nil {
		return f, err
	}
	names := tileNames(tiles)
	for _, t := range tiles {
		f.Tiles = append(f.Tiles, fileTile(t, names[t.ParentID]))
	}
	hosts, err := m.cfg.DB.Hosts(ctx)
	if err != nil {
		return f, err
	}
	for _, h := range hosts {
		if !h.Self {
			f.Hosts = append(f.Hosts, Host{h.Name, h.Addresses})
		}
	}
	list, err := m.cfg.Profiles.Profiles(ctx)
	if err != nil {
		return f, err
	}
	for _, p := range list {
		var items []profiles.Item
		if err := json.Unmarshal([]byte(p.Items), &items); err != nil {
			return f, fmt.Errorf("backup: profile %d: %w", p.ID, err)
		}
		f.Profiles = append(f.Profiles, Profile{p.Name, items})
	}
	return f, nil
}

// HandleExport serves GET /api/v1/backup/export.
func (m *Manager) HandleExport(w http.ResponseWriter, r *http.Request) {
	f, err := m.Export(r.Context())
	if err != nil {
		m.cfg.Log.Warn("backup: export", "err", err)
		httpError(w, http.StatusInternalServerError, "the settings could not be exported")
		return
	}
	_ = m.cfg.DB.Audit(r.Context(), store.AuditEntry{Origin: store.OriginLocal, UID: os.Getuid(),
		Action: "hearth.export", Target: "settings", Result: "ok"})
	writeJSON(w, http.StatusOK, f)
}

// parse reads an untrusted file: this format and version, no unknown field.
func parse(s string) (File, error) {
	var f File
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return f, errors.New("this is not a Hearth settings file")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return f, errors.New("this is not a Hearth settings file")
	}
	switch {
	case f.Format != format:
		return f, errors.New("this is not a Hearth settings file")
	case f.Version < 1 || f.Version > version:
		return f, fmt.Errorf("this file has version %d; this Hearth reads versions 1 to %d", f.Version, version)
	case len(f.Hosts) > maxEntries || len(f.Settings) > maxEntries || len(f.AlertRules) > maxEntries || len(f.Tiles) > maxEntries || len(f.Profiles) > maxEntries:
		return f, errors.New("this file has too many entries")
	}
	return f, nil
}

// op is one previewed change, kept in the plan so that what runs is what was
// shown.
type op struct {
	item  actions.Item
	apply func(ctx context.Context) error
}

// collector gathers a plan. Item.Detail is "add" or "update"; the UI words it.
type collector struct {
	ops     []op
	blocked []actions.Blocked
}

func (c *collector) add(id, name, detail string, apply func(ctx context.Context) error) {
	c.ops = append(c.ops, op{actions.Item{ID: id, Name: name, Detail: detail}, apply})
}

func (c *collector) block(id, name, reason, why string) {
	c.blocked = append(c.blocked, actions.Blocked{Item: actions.Item{ID: id, Name: name, Detail: why}, Reason: reason})
}

func (m *Manager) planSettings(ctx context.Context, f File, c *collector) error {
	keys := make([]string, 0, len(f.Settings))
	for k := range f.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		id := "setting:" + k
		var buf bytes.Buffer
		if err := api.ValidateSetting(k, f.Settings[k]); err != nil {
			c.block(id, k, "invalid", err.Error())
			continue
		}
		if err := json.Compact(&buf, f.Settings[k]); err != nil {
			c.block(id, k, "invalid", "invalid JSON")
			continue
		}
		cur, ok, err := m.cfg.DB.Setting(ctx, k)
		if err != nil {
			return err
		}
		if ok && bytes.Equal(cur, buf.Bytes()) {
			continue
		}
		detail := "add"
		if ok {
			detail = "update"
		}
		value := json.RawMessage(buf.Bytes())
		c.add(id, k, detail, func(ctx context.Context) error { return m.cfg.DB.SetSetting(ctx, k, value) })
	}
	if m.cfg.Weekly != nil {
		on, err := m.cfg.Weekly.Enabled(ctx)
		if err != nil {
			return err
		}
		if on != f.WeeklyReport {
			want := f.WeeklyReport
			c.add("weekly:report", "weekly report", "update", func(ctx context.Context) error { return m.cfg.Weekly.SetEnabled(ctx, want) })
		}
	}
	return nil
}

func (m *Manager) planRules(ctx context.Context, f File, c *collector) error {
	cur, err := m.cfg.DB.AlertRules(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, r := range f.AlertRules {
		id := "rule:" + r.Name
		s := store.AlertRule{Name: r.Name, Metric: r.Metric, Target: r.Target, Op: r.Op, Threshold: r.Threshold, ForSec: r.ForSec,
			Severity: r.Severity, Enabled: r.Enabled, QuietFrom: r.QuietFrom, QuietTo: r.QuietTo}
		if err := alerts.Validate(s); err != nil {
			c.block(id, r.Name, "invalid", err.Error())
			continue
		}
		if seen[r.Name] {
			c.block(id, r.Name, "invalid", "listed twice")
			continue
		}
		seen[r.Name] = true
		i := indexBy(cur, func(x store.AlertRule) string { return x.Name }, r.Name)
		if i < 0 {
			c.add(id, r.Name, "add", func(ctx context.Context) error {
				_, err := m.cfg.DB.CreateAlertRule(ctx, s)
				return err
			})
			continue
		}
		if fileRule(cur[i]) == r {
			continue
		}
		s.ID = cur[i].ID
		c.add(id, r.Name, "update", func(ctx context.Context) error { return m.cfg.DB.UpdateAlertRule(ctx, s) })
	}
	return nil
}

func (m *Manager) planHosts(ctx context.Context, f File, c *collector) error {
	cur, err := m.cfg.DB.Hosts(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, x := range f.Hosts {
		id := "host:" + x.Name
		h := store.Host{Name: x.Name, Addresses: x.Addresses}
		if err := homepage.ValidateHost(&h); err != nil {
			c.block(id, x.Name, "invalid", err.Error())
			continue
		}
		if seen[h.Name] {
			c.block(id, x.Name, "invalid", "listed twice")
			continue
		}
		seen[h.Name] = true
		// Every service on the host follows, so the preview shows where to.
		label := h.Name + " (" + strings.Join(h.Addresses, ", ") + ")"
		i := indexBy(cur, func(x store.Host) string { return x.Name }, h.Name)
		switch {
		case i < 0:
			c.add(id, label, "add", func(ctx context.Context) error {
				_, err := m.cfg.DB.CreateHost(ctx, h)
				return err
			})
		case cur[i].Self:
			c.block(id, x.Name, "invalid", "that is this machine")
		case !slices.Equal(cur[i].Addresses, h.Addresses):
			h.ID = cur[i].ID
			c.add(id, label, "update", func(ctx context.Context) error { return m.cfg.DB.UpdateHost(ctx, h) })
		}
	}
	return nil
}

// planned is t as the store would hold it, for comparing.
func planned(t store.Tile) store.Tile {
	t.Position, t.HostID, t.URLs, t.CertSHA, t.Opens, t.OpenedAt = 0, 0, nil, "", 0, 0
	t.MoreURLs, t.Tags = slices.Clone(t.MoreURLs), slices.Clone(t.Tags)
	if len(t.MoreURLs) == 0 {
		t.MoreURLs = nil
	}
	if len(t.Tags) == 0 {
		t.Tags = nil
	}
	return t
}

func (m *Manager) planTiles(ctx context.Context, f File, c *collector) error {
	cur, err := m.cfg.DB.Tiles(ctx)
	if err != nil {
		return err
	}
	// Apps before their helpers, which name them.
	list := slices.Clone(f.Tiles)
	rank := func(t Tile) int {
		if t.Parent != "" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(list, func(a, b Tile) int { return rank(a) - rank(b) })
	seen, helpers := map[string]bool{}, map[string]bool{}
	for _, t := range list {
		helpers[t.Name] = t.Parent != ""
	}
	alias, pin := map[string]string{}, map[int]string{} // whose they are
	names := tileNames(cur)
	for _, t := range cur {
		alias[t.Alias], pin[t.Pin] = t.Name, t.Name
		if _, ok := helpers[t.Name]; !ok {
			helpers[t.Name] = t.ParentID != 0
		}
	}
	for _, t := range list {
		id := "tile:" + t.Name
		s := store.Tile{Name: t.Name, URL: t.URL, Description: t.Description, Icon: t.Icon, Group: t.Group, Container: t.Container,
			HealthCheck: t.HealthCheck, CheckPort: t.CheckPort, MoreURLs: slices.Clone(t.MoreURLs), Alias: t.Alias, Tags: slices.Clone(t.Tags),
			SameTab: t.SameTab, Pin: t.Pin, Paused: t.Paused, Alert: t.Alert, CheckPath: t.CheckPath, CheckMethod: t.CheckMethod,
			CheckCodes: t.CheckCodes, CheckTimeout: t.CheckTimeout, LoginDown: t.LoginDown,
			Size: t.Size, Favourite: t.Favourite, Hidden: t.Hidden, Card: t.Card}
		if err := homepage.Validate(ctx, m.cfg.DB, &s); err != nil {
			c.block(id, t.Name, "invalid", err.Error())
			continue
		}
		if seen[s.Name] {
			c.block(id, t.Name, "invalid", "listed twice")
			continue
		}
		if isHelper, ok := helpers[t.Parent]; t.Parent != "" && (!ok || isHelper) {
			c.block(id, t.Name, "invalid", "the app it helps is not there, or is a helper itself")
			continue
		}
		seen[s.Name] = true
		// A short name or a digit that another service has stays with it.
		if o, ok := alias[s.Alias]; ok && o != s.Name {
			s.Alias = ""
		}
		if o, ok := pin[s.Pin]; ok && o != s.Name {
			s.Pin = 0
		}
		alias[s.Alias], pin[s.Pin] = s.Name, s.Name
		// A service opens this address and may be health-checked, so the
		// preview shows where it leads, not just what it is called.
		label := s.Name + " (" + strings.Join(cleanURLs(append([]string{s.URL}, s.MoreURLs...)), ", ")
		if s.CheckPort > 0 {
			label += ", TCP port " + strconv.Itoa(s.CheckPort)
		}
		label += ")"
		parent := t.Parent
		i := indexBy(cur, func(x store.Tile) string { return x.Name }, s.Name)
		if i < 0 {
			c.add(id, label, "add", func(ctx context.Context) error {
				if err := m.setParent(ctx, &s, parent); err != nil {
					return err
				}
				_, err := m.cfg.DB.CreateTile(ctx, s)
				return err
			})
			continue
		}
		old := cur[i]
		s.ID = old.ID
		// What export takes out must not read as a change, or import would
		// drop the credential or the icon the service still has.
		was := fileTile(old, names[old.ParentID])
		if s.URL == was.URL {
			s.URL = old.URL
		}
		if slices.Equal(s.MoreURLs, was.MoreURLs) {
			s.MoreURLs = old.MoreURLs
		}
		if s.CheckPath == was.CheckPath {
			s.CheckPath = old.CheckPath
		}
		if bytes.Equal(homepage.ExportCard(s.Card), was.Card) {
			s.Card = old.Card
		}
		if s.Icon == "" {
			s.Icon = old.Icon
		}
		if s.Alias == "" {
			s.Alias = old.Alias
		}
		if f.Version == 1 { // it knows nothing of these
			s.MoreURLs, s.Tags, s.SameTab, s.Pin, s.Paused, s.Alert = old.MoreURLs, old.Tags, old.SameTab, old.Pin, old.Paused, old.Alert
			s.CheckPath, s.CheckMethod, s.CheckCodes, s.CheckTimeout, s.LoginDown = old.CheckPath, old.CheckMethod, old.CheckCodes, old.CheckTimeout, old.LoginDown
			s.Size, s.Favourite, s.Hidden, s.Card = old.Size, old.Favourite, old.Hidden, old.Card
			parent = names[old.ParentID]
		}
		if parent == names[old.ParentID] {
			s.ParentID = old.ParentID
			if reflect.DeepEqual(planned(old), planned(s)) {
				continue
			}
		}
		c.add(id, label, "update", func(ctx context.Context) error {
			if err := m.setParent(ctx, &s, parent); err != nil {
				return err
			}
			return m.cfg.DB.UpdateTile(ctx, s)
		})
	}
	return nil
}

// setParent finds the app a helper names; it may have been added just now.
func (m *Manager) setParent(ctx context.Context, t *store.Tile, name string) error {
	t.ParentID = 0
	if name == "" {
		return nil
	}
	tiles, err := m.cfg.DB.Tiles(ctx)
	if err != nil {
		return err
	}
	i := indexBy(tiles, func(x store.Tile) string { return x.Name }, name)
	if i < 0 {
		return errors.New("the app it helps is not there")
	}
	t.ParentID = tiles[i].ID
	return nil
}

func (m *Manager) planProfiles(ctx context.Context, f File, c *collector) error {
	cur, err := m.cfg.Profiles.Profiles(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, p := range f.Profiles {
		id := "profile:" + p.Name
		if err := m.cfg.ValidateProfile(p.Name, p.Items); err != nil {
			c.block(id, p.Name, "invalid", err.Error())
			continue
		}
		if seen[p.Name] {
			c.block(id, p.Name, "invalid", "listed twice")
			continue
		}
		seen[p.Name] = true
		items, err := json.Marshal(p.Items)
		if err != nil {
			return err
		}
		i := indexBy(cur, func(x store.Profile) string { return x.Name }, p.Name)
		if i < 0 {
			c.add(id, p.Name, "add", func(ctx context.Context) error {
				_, err := m.cfg.Profiles.AddProfile(ctx, store.Profile{Name: p.Name, Items: string(items)})
				return err
			})
			continue
		}
		if cur[i].Items == string(items) {
			continue
		}
		if !cur[i].ActivatedAt.IsZero() { // its undo list belongs to the old items
			c.block(id, p.Name, "active", "")
			continue
		}
		s := cur[i]
		s.Items = string(items)
		c.add(id, p.Name, "update", func(ctx context.Context) error { return m.cfg.Profiles.UpdateProfile(ctx, s) })
	}
	return nil
}

func indexBy[T any](list []T, key func(T) string, want string) int {
	for i := range list {
		if key(list[i]) == want {
			return i
		}
	}
	return -1
}

func (m *Manager) plan(ctx context.Context, r actions.Request) (actions.Plan, error) {
	f, err := parse(r.Params["file"])
	if err != nil {
		return actions.Plan{}, actions.Errorf(http.StatusBadRequest, "%s", err.Error())
	}
	c := &collector{}
	for _, step := range []func(context.Context, File, *collector) error{m.planSettings, m.planRules, m.planHosts, m.planTiles, m.planProfiles} {
		if err := step(ctx, f, c); err != nil {
			return actions.Plan{}, err
		}
	}
	items := make([]actions.Item, 0, len(c.ops))
	for _, o := range c.ops {
		items = append(items, o.item)
	}
	return actions.Plan{Summary: strconv.Itoa(len(items)), Items: items, Blocked: c.blocked, State: c.ops}, nil
}

func (m *Manager) run(ctx context.Context, _ actions.Request, plan actions.Plan) (actions.Result, error) {
	ops, _ := plan.State.([]op)
	var res actions.Result
	// The way back: nothing changes unless this copy exists.
	if _, err := m.Create(ctx); err != nil {
		return res, fmt.Errorf("no backup could be made first, so nothing was changed: %w", err)
	}
	for _, o := range ops {
		if err := o.apply(ctx); err != nil {
			m.cfg.Log.Warn("backup: import", "item", o.item.ID, "err", err)
			res.Failed = append(res.Failed, actions.Blocked{Item: o.item, Reason: "error"})
			continue
		}
		res.Done++
	}
	if m.cfg.RulesChanged != nil {
		m.cfg.RulesChanged(ctx)
	}
	if m.cfg.TilesChanged != nil {
		m.cfg.TilesChanged(ctx)
	}
	return res, nil
}

// Register adds hearth/import (previewed, S15) and hearth/backup.
func (m *Manager) Register(reg *actions.Registry) {
	reg.Register(actions.Action{
		Kind: "hearth", Name: "import", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if r.Target != "settings" || len(r.Params) != 1 || r.Params["file"] == "" {
				return errors.New(`target must be "settings" and params one "file"`)
			}
			if len(r.Params["file"]) > maxFile {
				return errors.New("this file is too large")
			}
			return nil
		},
		Plan: m.plan,
		Run:  m.run,
	})
	reg.Register(actions.Action{
		Kind: "hearth", Name: "backup", Risk: actions.Safe,
		Validate: func(r actions.Request) error {
			if r.Target != "database" || len(r.Params) != 0 {
				return errors.New(`target must be "database" and params empty`)
			}
			return nil
		},
		Plan: func(context.Context, actions.Request) (actions.Plan, error) {
			return actions.Plan{Summary: "database", Items: []actions.Item{{ID: "database", Name: "database"}}}, nil
		},
		Run: func(ctx context.Context, _ actions.Request, _ actions.Plan) (actions.Result, error) {
			if _, err := m.Create(ctx); err != nil {
				return actions.Result{}, err
			}
			return actions.Result{Done: 1}, nil
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
