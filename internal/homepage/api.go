package homepage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// API serves the Launcher's routes.
type API struct {
	DB      Store
	Checker *Checker
	Doctor  *Doctor
	Icons   *Collection
	Weather *Weather
	Cards   *Cards
	Ports   *Ports
	Import  *Importer
	// Containers and Newer say which services run in a container for whose
	// image the last look at the registries found a newer one. Both may be nil.
	Containers func(ctx context.Context) (map[string]ContainerState, error)
	Newer      func(ctx context.Context) []string // IDs of images in use

	busy chan struct{} // lookups and diagnoses at once
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// Register adds the routes to mux.
func (a *API) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	a.busy = make(chan struct{}, 4)
	mux.HandleFunc("GET /api/v1/launcher", a.list)
	mux.HandleFunc("GET /api/v1/launcher/open", a.open)
	mux.HandleFunc("POST /api/v1/launcher/look", a.look)
	mux.HandleFunc("POST /api/v1/launcher/services", a.create)
	mux.HandleFunc("PUT /api/v1/launcher/services/{id}", a.update)
	mux.HandleFunc("DELETE /api/v1/launcher/services/{id}", a.remove)
	mux.HandleFunc("POST /api/v1/launcher/services/{id}/why", a.why)
	mux.HandleFunc("PUT /api/v1/launcher/services/{id}/certificate", a.certificate)
	mux.HandleFunc("POST /api/v1/launcher/icons", a.upload)
	mux.HandleFunc("POST /api/v1/launcher/hosts", a.createHost)
	mux.HandleFunc("PUT /api/v1/launcher/hosts/{id}", a.updateHost)
	mux.HandleFunc("DELETE /api/v1/launcher/hosts/{id}", a.removeHost)
	a.registerArrange(mux)
	a.registerCards(mux)
	mux.HandleFunc("POST /api/v1/launcher/ports", a.ports)
	mux.HandleFunc("POST /api/v1/launcher/seen", a.seen)
	a.registerImport(mux)
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	tiles, err := a.DB.Tiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return
	}
	hosts, err := a.DB.Hosts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the hosts could not be read")
		return
	}
	icons := map[string]string{} // each picture once
	for _, t := range tiles {
		if sha, ok := strings.CutPrefix(t.Icon, "upload:"); ok && icons[t.Icon] == "" {
			if mime, data, err := a.DB.Icon(r.Context(), sha); err == nil {
				icons[t.Icon] = dataURI(mime, data)
			}
		}
	}
	layout, ok, err := a.DB.Setting(r.Context(), store.LayoutKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the layout could not be read")
		return
	}
	if !ok {
		layout = json.RawMessage(`{"pages":[],"groups":[]}`)
	}
	background, err := a.DB.BackgroundSHA(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the background could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": tiles, "hosts": hosts, "status": a.snapshot(), "icons": icons, "layout": layout, "background": background, "keys": a.keyInfos(tiles), "cards": a.cardStates(), "newer": a.newer(r.Context(), tiles)})
}

// newer lists the services whose app has an image update waiting. Nobody is
// asked for it: it is what the user's or an automation's last look found.
func (a *API) newer(ctx context.Context, tiles []store.Tile) []int64 {
	out := []int64{}
	if a.Newer == nil || a.Containers == nil || !slices.ContainsFunc(tiles, func(t store.Tile) bool { return t.Container != "" }) {
		return out
	}
	images := a.Newer(ctx)
	if len(images) == 0 {
		return out
	}
	boxes, err := a.Containers(ctx)
	if err != nil {
		return out // the tiles say themselves when Docker does not answer
	}
	for _, t := range tiles {
		if box, ok := boxes[t.Container]; ok && t.Container != "" && slices.Contains(images, box.ImageID) {
			out = append(out, t.ID)
		}
	}
	return out
}

func (a *API) cardStates() map[int64]CardState {
	if a.Cards == nil {
		return map[int64]CardState{}
	}
	return a.Cards.Snapshot()
}

func (a *API) snapshot() map[int64]Status {
	if a.Checker == nil {
		return map[int64]Status{}
	}
	return a.Checker.Snapshot()
}

// best is the address to open: the one that answered last, else the first.
func best(t store.Tile, st Status) string {
	if st.URL != "" && slices.Contains(t.URLs, st.URL) {
		return st.URL
	}
	return t.URL
}

// open serves hearth open: the address of one saved service. It opens
// nothing, and a name that is not saved gives nothing.
func (a *API) open(w http.ResponseWriter, r *http.Request) {
	alias := r.URL.Query().Get("alias")
	if !ValidAlias(alias) {
		writeError(w, http.StatusBadRequest, "not a short name")
		return
	}
	tiles, err := a.DB.Tiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return
	}
	for _, t := range tiles {
		if t.Alias == alias && ValidLink(t.URL) == nil {
			writeJSON(w, http.StatusOK, map[string]string{"name": t.Name, "url": best(t, a.snapshot()[t.ID])})
			return
		}
	}
	writeError(w, http.StatusNotFound, "no service has this short name")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, what string) bool {
	b, err := io.ReadAll(r.Body)
	if err != nil || decodeStrict(b, v) != nil {
		writeError(w, http.StatusBadRequest, what)
		return false
	}
	return true
}

// decodeStrict reads one JSON object with known fields only.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one value")
	}
	return nil
}

// enter admits a few lookups at a time; leave ends one.
func (a *API) enter(w http.ResponseWriter) bool {
	select {
	case a.busy <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "too many checks at once; try again in a moment")
		return false
	}
}

func (a *API) leave() { <-a.busy }

func (a *API) look(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Address string `json:"address"`
	}
	if !readJSON(w, r, &v, "not an address") || !a.enter(w) {
		return
	}
	defer a.leave()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	f, err := a.Checker.Look(ctx, v.Address)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	addr, err := store.SplitAddress(f.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "not an address")
		return
	}
	f.HostName = addr.Host
	if hosts, err := a.DB.Hosts(ctx); err == nil {
		for _, h := range hosts {
			if h.Self && store.SelfHost(addr.Host) || slices.ContainsFunc(h.Addresses, func(x string) bool { return strings.EqualFold(x, addr.Host) }) {
				f.HostID, f.HostName = h.ID, h.Name
			}
		}
	}
	if tiles, err := a.DB.Tiles(ctx); err == nil {
		for _, t := range tiles {
			if x, err := store.SplitAddress(t.URL); err == nil && f.HostID != 0 && t.HostID == f.HostID && portOf(x) == portOf(addr) && strings.Trim(x.Path, "/") == strings.Trim(addr.Path, "/") {
				f.Existing = t.Name
			}
		}
	}
	if f.ownIcon != nil {
		if icon, err := a.keepIcon(ctx, f.ownMime, f.ownIcon); err == nil {
			f.Icon, f.IconData = icon, dataURI(f.ownMime, f.ownIcon)
		}
	}
	writeJSON(w, http.StatusOK, f)
}

func (a *API) readService(w http.ResponseWriter, r *http.Request, id int64) (store.Tile, bool) {
	var t store.Tile
	if !readJSON(w, r, &t, "not a service") {
		return t, false
	}
	t.ID = id
	if err := Validate(r.Context(), a.DB, &t); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return t, false
	}
	tiles, err := a.DB.Tiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return t, false
	}
	if id == 0 && len(tiles) >= MaxServices {
		writeError(w, http.StatusBadRequest, "at most "+strconv.Itoa(MaxServices)+" services")
		return t, false
	}
	if err := validParent(t, tiles); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return t, false
	}
	return t, true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

// saved answers a write: 204, or what went wrong.
func (a *API) saved(w http.ResponseWriter, r *http.Request, err error, taken string) {
	if err != nil {
		a.failed(w, err, taken)
		return
	}
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) failed(w http.ResponseWriter, err error, taken string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "it is not there any more")
	case errors.Is(err, store.ErrTaken):
		writeError(w, http.StatusConflict, taken)
	case errors.Is(err, store.ErrInUse):
		writeError(w, http.StatusConflict, "services still use this host")
	default:
		writeError(w, http.StatusInternalServerError, "it could not be saved")
	}
}

func (a *API) changed(ctx context.Context) {
	if a.Checker != nil {
		a.Checker.Changed(ctx)
	}
	if a.Cards != nil {
		a.Cards.Changed()
	}
}

const (
	takenService = "another service has this short name or digit"
	takenHost    = "another host has this name"
)

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	t, ok := a.readService(w, r, 0)
	if !ok {
		return
	}
	id, err := a.DB.CreateTile(r.Context(), t)
	if err != nil {
		a.failed(w, err, takenService)
		return
	}
	a.changed(r.Context())
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (a *API) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if t, ok := a.readService(w, r, id); ok {
		err := a.DB.UpdateTile(r.Context(), t)
		if err == nil && a.Cards != nil {
			if err := a.Cards.Fit(t); err != nil {
				a.Cards.Log.Warn("launcher: the keys of a changed card could not be deleted", "err", err)
			}
		}
		a.saved(w, r, err, takenService)
	}
}

func (a *API) remove(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		err := a.DB.DeleteTile(r.Context(), id)
		if err == nil && a.Cards != nil {
			if err := a.Cards.Tidy(r.Context()); err != nil {
				a.Cards.Log.Warn("launcher: the keys of a removed service could not be deleted", "err", err)
			}
		}
		a.saved(w, r, err, "")
	}
}

func (a *API) why(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok || !a.enter(w) {
		return
	}
	defer a.leave()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	tiles, err := a.DB.Tiles(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return
	}
	i := slices.IndexFunc(tiles, func(t store.Tile) bool { return t.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "no such service")
		return
	}
	t := tiles[i]
	t.URL = best(t, a.snapshot()[id])
	var helpers []store.Tile
	for _, x := range tiles {
		if x.ParentID == id && !x.Paused {
			helpers = append(helpers, x)
		}
	}
	why := a.Doctor.Diagnose(ctx, t, helpers)
	if up, all := neighbours(t, tiles, a.snapshot()); all > 0 && why.Reason != WhyWorks {
		why.Facts = append(why.Facts, Fact{"neighbours", strconv.Itoa(up) + "/" + strconv.Itoa(all)})
	}
	writeJSON(w, http.StatusOK, why)
}

// certificate remembers the fingerprint the user saw and accepted, or
// forgets it with "".
func (a *API) certificate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var v struct {
		SHA256 string `json:"sha256"`
	}
	if !readJSON(w, r, &v, "not a fingerprint") {
		return
	}
	if v.SHA256 != "" && !shaRe.MatchString(v.SHA256) {
		writeError(w, http.StatusBadRequest, "not a fingerprint")
		return
	}
	a.saved(w, r, a.DB.SetTileCert(r.Context(), id, v.SHA256), "")
}

func (a *API) readHost(w http.ResponseWriter, r *http.Request) (store.Host, bool) {
	var v struct {
		Name      string   `json:"name"`
		Addresses []string `json:"addresses"`
	}
	if !readJSON(w, r, &v, "not a host") {
		return store.Host{}, false
	}
	h := store.Host{Name: v.Name, Addresses: v.Addresses}
	if err := ValidateHost(&h); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return h, false
	}
	return h, true
}

func (a *API) createHost(w http.ResponseWriter, r *http.Request) {
	h, ok := a.readHost(w, r)
	if !ok {
		return
	}
	if hosts, err := a.DB.Hosts(r.Context()); err == nil && len(hosts) >= MaxHosts {
		writeError(w, http.StatusBadRequest, "at most "+strconv.Itoa(MaxHosts)+" hosts")
		return
	}
	id, err := a.DB.CreateHost(r.Context(), h)
	if err != nil {
		a.failed(w, err, takenHost)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (a *API) updateHost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if h, ok := a.readHost(w, r); ok {
		h.ID = id
		a.saved(w, r, a.DB.UpdateHost(r.Context(), h), takenHost)
	}
}

func (a *API) removeHost(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		a.saved(w, r, a.DB.DeleteHost(r.Context(), id), "")
	}
}

// upload stores an icon: the body is the file itself.
func (a *API) upload(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, MaxIcon+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "the upload failed")
		return
	}
	mime, data, err := CheckIcon(b)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	icon, err := a.keepIcon(r.Context(), mime, data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the icon could not be saved")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"icon": icon, "data": dataURI(mime, data)})
}

// neighbours counts the other services on t's host that were looked at, and
// those of them that answer: "is it only this one?".
func neighbours(t store.Tile, tiles []store.Tile, states map[int64]Status) (up, all int) {
	at := func(u string) string {
		if addr, err := store.SplitAddress(u); err == nil {
			return strings.ToLower(addr.Host)
		}
		return ""
	}
	host := at(t.URL)
	if host == "" {
		return 0, 0
	}
	for _, x := range tiles {
		s, ok := states[x.ID]
		if x.ID == t.ID || x.Paused || !ok || at(best(x, s)) != host {
			continue
		}
		all++
		switch s.State {
		case StateUp, StateSlow, StateLogin, StateWarn:
			up++
		}
	}
	return up, all
}
