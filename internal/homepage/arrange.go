package homepage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// The Launcher's layout, its use counts, its background and what it fetches
// from outside (docs/specs/plus.md C8, R3).

func (a *API) registerArrange(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("PUT /api/v1/launcher/layout", a.layout)
	mux.HandleFunc("POST /api/v1/launcher/services/{id}/opened", a.opened)
	mux.HandleFunc("DELETE /api/v1/launcher/uses", a.clearUses)
	mux.HandleFunc("GET /api/v1/launcher/background", a.background)
	mux.HandleFunc("PUT /api/v1/launcher/background", a.setBackground)
	mux.HandleFunc("DELETE /api/v1/launcher/background", a.removeBackground)
	mux.HandleFunc("POST /api/v1/launcher/collection/search", a.searchIcons)
	mux.HandleFunc("POST /api/v1/launcher/places", a.places)
	mux.HandleFunc("GET /api/v1/launcher/weather", a.weather)
}

// place is where one service stands.
type place struct {
	ID        int64  `json:"id"`
	Group     string `json:"group"`
	Size      string `json:"size"`
	Favourite bool   `json:"favourite"`
	Hidden    bool   `json:"hidden"`
}

// readLayout checks a whole layout: the pages and groups, and every service
// in a group that is among them.
func readLayout(body []byte) (json.RawMessage, []store.Tile, error) {
	var v struct {
		Pages    []string            `json:"pages"`
		Groups   []api.LauncherGroup `json:"groups"`
		Services []place             `json:"services"`
	}
	if err := decodeStrict(body, &v); err != nil {
		return nil, nil, errors.New("not a layout")
	}
	l := api.LauncherLayout{Pages: v.Pages, Groups: v.Groups}
	if l.Pages == nil {
		l.Pages = []string{}
	}
	if l.Groups == nil {
		l.Groups = []api.LauncherGroup{}
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return nil, nil, err
	}
	if err := api.ValidateSetting(store.LayoutKey, raw); err != nil {
		return nil, nil, err
	}
	if len(v.Services) > MaxServices {
		return nil, nil, errors.New("too many services")
	}
	seen := map[int64]bool{}
	tiles := make([]store.Tile, 0, len(v.Services))
	for _, s := range v.Services {
		switch {
		case s.ID < 1 || seen[s.ID]:
			return nil, nil, errors.New("each service stands in one place")
		case !validSize(s.Size):
			return nil, nil, errors.New("a tile is an icon, compact or a card")
		case s.Group != "" && !slices.ContainsFunc(l.Groups, func(g api.LauncherGroup) bool { return g.Name == s.Group }):
			return nil, nil, errors.New("a service is in a group that is not in the layout")
		}
		seen[s.ID] = true
		tiles = append(tiles, store.Tile{ID: s.ID, Group: s.Group, Size: s.Size, Favourite: s.Favourite, Hidden: s.Hidden})
	}
	return raw, tiles, nil
}

func validSize(s string) bool { return s == "" || s == "icon" || s == "compact" || s == "card" }

func (a *API) layout(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "not a layout")
		return
	}
	raw, tiles, err := readLayout(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.DB.SaveLayout(r.Context(), raw, tiles); err != nil {
		writeError(w, http.StatusInternalServerError, "the layout could not be saved")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) opened(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		if err := a.DB.CountOpen(r.Context(), id); err != nil {
			a.failed(w, err, "")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *API) clearUses(w http.ResponseWriter, r *http.Request) {
	if err := a.DB.ClearOpens(r.Context()); err != nil {
		a.failed(w, err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) background(w http.ResponseWriter, r *http.Request) {
	_, data, err := a.DB.Background(r.Context())
	if err != nil {
		a.failed(w, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"data": dataURI("image/jpeg", data)})
}

func (a *API) setBackground(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, MaxBackground+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "the upload failed")
		return
	}
	if !a.enter(w) { // one picture takes memory
		return
	}
	defer a.leave()
	data, err := CheckBackground(b)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sha := IconSHA(data)
	if err := a.DB.SetBackground(r.Context(), sha, data); err != nil {
		writeError(w, http.StatusInternalServerError, "the picture could not be saved")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"background": sha})
}

func (a *API) removeBackground(w http.ResponseWriter, r *http.Request) {
	if err := a.DB.SetBackground(r.Context(), "", nil); err != nil {
		a.failed(w, err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func dataURI(mime string, data []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// keepIcon stores a checked icon and returns the name a service saves.
func (a *API) keepIcon(ctx context.Context, mime string, data []byte) (string, error) {
	sha := IconSHA(data)
	if err := a.DB.PutIcon(ctx, sha, mime, data); err != nil {
		return "", err
	}
	// An icon whose form is never saved goes after a day.
	_ = a.DB.DropOrphanIcons(ctx, 24*time.Hour)
	return "upload:" + sha, nil
}

// IconHit is an icon of the collection, stored and ready to choose.
type IconHit struct {
	Name string `json:"name"`
	Icon string `json:"icon"`
	Data string `json:"data"`
}

func (a *API) searchIcons(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Query string `json:"query"`
	}
	if !readJSON(w, r, &v, "not a search") {
		return
	}
	if !textOK(v.Query, 1, 80) {
		writeError(w, http.StatusBadRequest, "type a name to search for")
		return
	}
	if !a.enter(w) {
		return
	}
	defer a.leave()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	list, err := a.Icons.Search(ctx, v.Query)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the icon collection does not answer")
		return
	}
	out := []IconHit{}
	for _, x := range list {
		icon, err := a.keepIcon(ctx, x.mime, x.data)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the icons could not be saved")
			return
		}
		out = append(out, IconHit{x.Name, icon, dataURI(x.mime, x.data)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"icons": out})
}

func (a *API) places(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Name string `json:"name"`
		Lang string `json:"lang"`
	}
	if !readJSON(w, r, &v, "not a place") {
		return
	}
	if !textOK(v.Name, 2, 80) || v.Lang != "en" && v.Lang != "ar" {
		writeError(w, http.StatusBadRequest, "type the name of a place")
		return
	}
	if !a.enter(w) {
		return
	}
	defer a.leave()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := a.Weather.Find(ctx, v.Name, v.Lang)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the weather service does not answer")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"places": list})
}

// weather answers for the saved place only, and only while the card is on.
func (a *API) weather(w http.ResponseWriter, r *http.Request) {
	raw, ok, err := a.DB.Setting(r.Context(), "launcher")
	var v struct {
		Cards struct {
			Weather *api.Place `json:"weather"`
		} `json:"cards"`
	}
	if err != nil || !ok || json.Unmarshal(raw, &v) != nil || v.Cards.Weather == nil {
		writeError(w, http.StatusNotFound, "no place is set")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now, err := a.Weather.Now(ctx, *v.Cards.Weather)
	if err != nil && now.Time == 0 {
		w.Header().Set("Retry-After", strconv.Itoa(60))
		writeError(w, http.StatusBadGateway, "the weather service does not answer")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"now": now, "failed": err != nil})
}
