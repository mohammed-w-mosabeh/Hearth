package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// SettingsStore persists settings (store.DB in production).
type SettingsStore interface {
	Setting(ctx context.Context, key string) (json.RawMessage, bool, error)
	SetSetting(ctx context.Context, key string, value json.RawMessage) error
}

// maxSettingBytes bounds one stored setting.
const maxSettingBytes = 32 << 10

// settingKeys is the closed list of settings the UI may read and write,
// each with a validator for its value.
var settingKeys = map[string]func(json.RawMessage) error{
	"home.layout":     validateHomeLayout,
	"home.snoozed":    validateSnoozed,
	"apps.favorites":  validateFavorites,
	"launcher":        validateLauncher,
	"launcher.layout": validateLauncherLayout,
}

// cardIDRe matches Home card IDs such as "cpu" or "disk:/home".
var cardIDRe = lazyre.New(`^[a-z][a-z0-9]*(:[A-Za-z0-9._@:/ -]{1,190})?$`)

// validateHomeLayout accepts {"order": [ids], "hidden": [ids]}.
func validateHomeLayout(v json.RawMessage) error {
	var l struct {
		Order  []string `json:"order"`
		Hidden []string `json:"hidden"`
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	// null would decode into an empty layout; require an object.
	if t := bytes.TrimSpace(v); len(t) == 0 || t[0] != '{' || dec.Decode(&l) != nil || !atEnd(dec) {
		return errors.New(`layout must be {"order": [...], "hidden": [...]}`)
	}
	if len(l.Order) > 256 || len(l.Hidden) > 256 {
		return errors.New("layout has too many cards")
	}
	for _, id := range append(l.Order, l.Hidden...) {
		if len(id) > 200 || !cardIDRe.MatchString(id) {
			return errors.New("layout has an invalid card id")
		}
	}
	return nil
}

// snoozeIDRe matches a Needs attention item ID (web/src/lib/health.ts):
// a source word, then optionally ":" and a subject with no control
// character (C0, DEL or C1), such as a unit, a mount point or a listener.
var snoozeIDRe = lazyre.New(`^[a-z][a-z.]{0,31}(:[^\p{Cc}]{1,290})?$`)

// maxSnoozed bounds the snoozed items (MAX_SNOOZED in health.ts).
const maxSnoozed = 200

// validateSnoozed accepts {"until": {item id: Unix ms}}, Home's items
// hidden from Needs attention for 24 h (ROADMAP 8.6).
func validateSnoozed(v json.RawMessage) error {
	var s struct {
		Until map[string]int64 `json:"until"`
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	if t := bytes.TrimSpace(v); len(t) == 0 || t[0] != '{' || dec.Decode(&s) != nil || !atEnd(dec) || s.Until == nil {
		return errors.New(`snoozed must be {"until": {"<item id>": <unix ms>}}`)
	}
	if len(s.Until) > maxSnoozed {
		return errors.New("too many snoozed items")
	}
	for id, until := range s.Until {
		if !snoozeIDRe.MatchString(id) || !utf8.ValidString(id) || until <= 0 {
			return errors.New("snoozed has an invalid item")
		}
	}
	return nil
}

// atEnd reports whether nothing but space follows the decoded value: the
// value is stored and served as it came, so it must be one JSON value.
func atEnd(dec *json.Decoder) bool {
	_, err := dec.Token()
	return err == io.EOF
}

// appIDRe matches desktop file IDs ("org.gnome.TextEditor", "Among Us",
// "appimage.obsidian-1.5.3"): no control character, no path separator.
var appIDRe = lazyre.New(`^[^/\p{Cc}]{1,255}$`)

// validateFavorites accepts {"ids": [app ids]}.
func validateFavorites(v json.RawMessage) error {
	var f struct {
		IDs []string `json:"ids"`
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	if t := bytes.TrimSpace(v); len(t) == 0 || t[0] != '{' || dec.Decode(&f) != nil || !atEnd(dec) {
		return errors.New(`favorites must be {"ids": [...]}`)
	}
	if len(f.IDs) > 500 {
		return errors.New("too many favorites")
	}
	for _, id := range f.IDs {
		if !appIDRe.MatchString(id) {
			return errors.New("favorites has an invalid app id")
		}
	}
	return nil
}

// searchPrefixRe is a word that starts a search elsewhere: "gh hearth".
var searchPrefixRe = lazyre.New(`^[\p{L}\p{N}!@._-]{1,12}$`)

// searchURL accepts a web address with one %s, for what the user typed.
func searchURL(s string) bool {
	u, err := url.Parse(strings.Replace(s, "%s", "x", 1))
	return err == nil && len(s) <= 500 && strings.Count(s, "%s") == 1 && !strings.ContainsFunc(s, unicode.IsSpace) &&
		(u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.Contains(strings.SplitN(s, "%s", 2)[0], "@") &&
		u.Hostname() == hostBefore(s)
}

// hostBefore is the host of s read only from what stands before %s, so that
// what is typed can never become part of it.
func hostBefore(s string) string {
	head, _, _ := strings.Cut(s, "%s")
	_, rest, ok := strings.Cut(head, "://")
	i := strings.IndexAny(rest, "/?#")
	if !ok || i < 0 {
		return ""
	}
	u, err := url.Parse(head[:len(head)-len(rest)+i])
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// validateLauncher accepts {"search": "" or a URL with %s, "prefixes":
// [{"prefix", "url"}]}: where the Launcher's box searches when no service
// matches.
func validateLauncher(v json.RawMessage) error {
	var l struct {
		Search   string `json:"search"`
		Prefixes []struct {
			Prefix string `json:"prefix"`
			URL    string `json:"url"`
		} `json:"prefixes"`
		View struct {
			Size    string `json:"size"`
			Sort    string `json:"sort"`
			Columns int    `json:"columns"`
		} `json:"view"`
		Cards struct {
			Clock   bool   `json:"clock"`
			Note    string `json:"note"`
			Weather *Place `json:"weather"`
		} `json:"cards"`
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	if t := bytes.TrimSpace(v); len(t) == 0 || t[0] != '{' || dec.Decode(&l) != nil || !atEnd(dec) {
		return errors.New(`launcher must be {"search": "...", "prefixes": [...]}`)
	}
	if l.Search != "" && !searchURL(l.Search) {
		return errors.New("the search address must be a web address with %s where the words go")
	}
	if len(l.Prefixes) > 30 {
		return errors.New("too many search prefixes")
	}
	seen := map[string]bool{}
	for _, p := range l.Prefixes {
		if !searchPrefixRe.MatchString(p.Prefix) || seen[p.Prefix] || !searchURL(p.URL) {
			return errors.New("a search prefix is one short word with a web address that has %s where the words go")
		}
		seen[p.Prefix] = true
	}
	if !slices.Contains([]string{"", "card", "compact", "icon"}, l.View.Size) || !slices.Contains([]string{"", "name", "used", "recent"}, l.View.Sort) || l.View.Columns < 0 || l.View.Columns > 8 {
		return errors.New("the view has a size, an order and at most 8 columns")
	}
	if utf8.RuneCountInString(l.Cards.Note) > 1000 || !utf8.ValidString(l.Cards.Note) {
		return errors.New("the note must be at most 1000 characters")
	}
	if w := l.Cards.Weather; w != nil && (!plainText(w.Name, 1, 100) || !(w.Lat >= -90 && w.Lat <= 90) || !(w.Lon >= -180 && w.Lon <= 180)) {
		return errors.New("the weather needs a place")
	}
	return nil
}

// Place is where the Launcher's weather card looks.
type Place struct {
	Name       string  `json:"name"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Fahrenheit bool    `json:"fahrenheit"`
}

// plainText accepts minLen to maxLen characters without control characters.
func plainText(s string, minLen, maxLen int) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= minLen && n <= maxLen && s == strings.TrimSpace(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Limits of the Launcher's layout.
const (
	maxLauncherPages  = 20
	maxLauncherGroups = 100
)

// GroupColours are the Launcher's group colours; "" is none.
var GroupColours = []string{"", "amber", "red", "green", "teal", "blue", "violet", "pink", "grey"}

// LauncherLayout is the setting launcher.layout.
type LauncherLayout struct {
	Pages  []string        `json:"pages"` // names, in order; none is one page without a name
	Groups []LauncherGroup `json:"groups"`
}

// LauncherGroup is one group, in page order.
type LauncherGroup struct {
	Name      string `json:"name"`
	Page      string `json:"page"`   // "" is the first
	Parent    string `json:"parent"` // the group it is inside, or ""
	Colour    string `json:"colour"`
	Collapsed bool   `json:"collapsed"`
}

// validateLauncherLayout accepts a LauncherLayout: names are unique, pages
// and parents exist, and a group inside a group holds no further one.
func validateLauncherLayout(v json.RawMessage) error {
	var l LauncherLayout
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	if t := bytes.TrimSpace(v); len(t) == 0 || t[0] != '{' || dec.Decode(&l) != nil || !atEnd(dec) {
		return errors.New(`the layout must be {"pages": [...], "groups": [...]}`)
	}
	if len(l.Pages) > maxLauncherPages || len(l.Groups) > maxLauncherGroups {
		return errors.New("at most 20 pages and 100 groups")
	}
	pages, groups := map[string]bool{"": true}, map[string]LauncherGroup{}
	for _, p := range l.Pages {
		if !plainText(p, 1, 40) || pages[p] {
			return errors.New("a page needs a name of its own, at most 40 characters")
		}
		pages[p] = true
	}
	for _, g := range l.Groups {
		if _, twice := groups[g.Name]; twice || !plainText(g.Name, 1, 40) {
			return errors.New("a group needs a name of its own, at most 40 characters")
		}
		groups[g.Name] = g
	}
	for _, g := range l.Groups {
		if !pages[g.Page] || !slices.Contains(GroupColours, g.Colour) {
			return errors.New("a group is on a page that exists, in one of Hearth's colours")
		}
		if up, ok := groups[g.Parent]; g.Parent != "" && (!ok || g.Parent == g.Name || up.Parent != "" || up.Page != g.Page) {
			return errors.New("a group can stand inside another of the same page, one level deep")
		}
	}
	return nil
}

// SettingKeys lists the settings the UI owns, sorted.
func SettingKeys() []string {
	return slices.Sorted(maps.Keys(settingKeys))
}

// ValidateSetting checks a value for key as PUT would.
func ValidateSetting(key string, v json.RawMessage) error {
	validate, ok := settingKeys[key]
	if !ok {
		return errors.New("unknown setting")
	}
	if len(v) > maxSettingBytes {
		return errors.New("setting too large")
	}
	return validate(v)
}

// RegisterSettings adds GET and PUT /api/v1/settings/{key}. A key that was
// never saved reads as JSON null.
func (s *Server) RegisterSettings(st SettingsStore) {
	s.API.HandleFunc("GET /api/v1/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if _, ok := settingKeys[key]; !ok {
			http.Error(w, "unknown setting", http.StatusNotFound)
			return
		}
		v, ok, err := st.Setting(r.Context(), key)
		if err != nil {
			s.log.Warn("settings: read failed", "key", key, "err", err)
			http.Error(w, "settings unavailable", http.StatusInternalServerError)
			return
		}
		if !ok {
			v = json.RawMessage("null")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(v) // #nosec G705 -- JSON validated on write, served as application/json with nosniff and CSP
	})
	s.API.HandleFunc("PUT /api/v1/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		validate, ok := settingKeys[key]
		if !ok {
			http.Error(w, "unknown setting", http.StatusNotFound)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, maxSettingBytes+1))
		if err != nil || len(b) > maxSettingBytes {
			http.Error(w, "setting too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err := validate(b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Store the compacted form so stored values never carry odd whitespace.
		var buf bytes.Buffer
		if err := json.Compact(&buf, b); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if err := st.SetSetting(r.Context(), key, buf.Bytes()); err != nil {
			s.log.Warn("settings: write failed", "key", key, "err", err)
			http.Error(w, "settings unavailable", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
