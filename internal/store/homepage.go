package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Tile is one homepage_tiles row: a service of the Launcher (docs/specs/
// plus.md C8). URL is its first address. A caller that saves one gives the
// whole URL, and the store finds or makes the host.
type Tile struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Icon        string `json:"icon"`  // "builtin:<name>", "upload:<sha256>" or ""
	Group       string `json:"group"` // "" for none
	Container   string `json:"container"`
	HealthCheck bool   `json:"health_check"`
	CheckPort   int    `json:"check_port"` // 1–65535: connect to this port of the URL's host; 0: check the URL itself
	Position    int64  `json:"position"`

	HostID       int64    `json:"host_id"`   // read only: it follows from URL
	MoreURLs     []string `json:"more_urls"` // whole addresses, tried after the host's
	Alias        string   `json:"alias"`     // "" lets the store make one
	Tags         []string `json:"tags"`
	SameTab      bool     `json:"same_tab"`
	Pin          int      `json:"pin"`       // 1–9: the digit that opens it; 0 for none
	ParentID     int64    `json:"parent_id"` // the app this one helps; 0 for none
	Paused       bool     `json:"paused"`
	Alert        bool     `json:"alert"`
	CheckPath    string   `json:"check_path"`
	CheckMethod  string   `json:"check_method"`  // "", "GET" or "HEAD"
	CheckCodes   string   `json:"check_codes"`   // "200-299,401"; "" is anything below 500
	CheckTimeout int      `json:"check_timeout"` // seconds; 0 is the default
	LoginDown    bool     `json:"login_down"`    // 401 and 403 count as down
	CertSHA      string   `json:"cert_sha"`      // the accepted certificate; SetTileCert changes it
	Size         string   `json:"size"`          // "icon", "compact", "card"; "" is the page's size
	Favourite    bool     `json:"favourite"`
	Hidden       bool     `json:"hidden"`
	Opens        int64    `json:"opens"`     // read only; CountOpen
	OpenedAt     int64    `json:"opened_at"` // read only; Unix ms

	// The live card, as internal/homepage checks it; null for none.
	Card json.RawMessage `json:"card"`

	// Every address in the order they are tried, URL first.
	URLs []string `json:"urls"`
}

// Host is one launcher_hosts row.
type Host struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Self      bool     `json:"self"`      // this machine
	Addresses []string `json:"addresses"` // names or IPs in the order they are tried; none for this machine
}

// ErrTaken is returned when a name, alias or digit belongs to another row.
var ErrTaken = errors.New("store: already used")

// ErrInUse is returned for a host that services still point to.
var ErrInUse = errors.New("store: still in use")

const tileCols = `id, name, url, description, icon, grp, container, health_check, check_port, position,
	COALESCE(host_id, 0), scheme, port, path, self_name, more_urls, alias, tags, same_tab, pin, COALESCE(parent_id, 0),
	paused, alert, check_path, check_method, check_codes, check_timeout, login_down, cert_sha,
	size, favourite, hidden, opens, opened_at, card`

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// Tiles returns all tiles in page order.
func (db *DB) Tiles(ctx context.Context) ([]Tile, error) {
	hosts, err := db.Hosts(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Host{}
	for _, h := range hosts {
		byID[h.ID] = h
	}
	rows, err := db.QueryContext(ctx, `SELECT `+tileCols+` FROM homepage_tiles ORDER BY position, id`)
	if err != nil {
		return nil, fmt.Errorf("store: tiles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Tile{}
	for rows.Next() {
		var t Tile
		var a Address
		var more, tags, url, card string
		if err := rows.Scan(&t.ID, &t.Name, &url, &t.Description, &t.Icon, &t.Group, &t.Container, &t.HealthCheck, &t.CheckPort, &t.Position,
			&t.HostID, &a.Scheme, &a.Port, &a.Path, &a.Host, &more, &t.Alias, &tags, &t.SameTab, &t.Pin, &t.ParentID,
			&t.Paused, &t.Alert, &t.CheckPath, &t.CheckMethod, &t.CheckCodes, &t.CheckTimeout, &t.LoginDown, &t.CertSHA,
			&t.Size, &t.Favourite, &t.Hidden, &t.Opens, &t.OpenedAt, &card); err != nil {
			return nil, fmt.Errorf("store: tiles: %w", err)
		}
		if err := errors.Join(json.Unmarshal([]byte(more), &t.MoreURLs), json.Unmarshal([]byte(tags), &t.Tags)); err != nil {
			return nil, fmt.Errorf("store: tile %d: %w", t.ID, err)
		}
		if t.Card = json.RawMessage("null"); json.Valid([]byte(card)) {
			t.Card = json.RawMessage(card)
		}
		if h, ok := byID[t.HostID]; ok {
			hosts := h.Addresses
			if h.Self {
				hosts = []string{a.Host}
				if a.Host == "" {
					hosts[0] = "127.0.0.1"
				}
			}
			for _, host := range hosts {
				a.Host = host
				t.URLs = append(t.URLs, a.String())
			}
		} else if url != "" { // never split: not an address this version reads
			t.URLs = []string{url}
		}
		t.URLs = append(t.URLs, t.MoreURLs...)
		if len(t.URLs) > 0 {
			t.URL = t.URLs[0]
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Hosts returns the hosts, this machine first, then by name.
func (db *DB) Hosts(ctx context.Context) ([]Host, error) { return readHosts(ctx, db) }

func readHosts(ctx context.Context, q queryer) ([]Host, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, self, addresses FROM launcher_hosts ORDER BY self DESC, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("store: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Host{}
	for rows.Next() {
		var h Host
		var addrs string
		if err := rows.Scan(&h.ID, &h.Name, &h.Self, &addrs); err != nil {
			return nil, fmt.Errorf("store: hosts: %w", err)
		}
		if err := json.Unmarshal([]byte(addrs), &h.Addresses); err != nil {
			return nil, fmt.Errorf("store: host %d: %w", h.ID, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// taken turns a UNIQUE failure into ErrTaken.
func taken(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrTaken
	}
	return err
}

func list(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v) // strings always encode
	return string(b)
}

// CreateHost adds a host.
func (db *DB) CreateHost(ctx context.Context, h Host) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO launcher_hosts (name, addresses, updated_at) VALUES (?, ?, ?)`, h.Name, list(h.Addresses), time.Now().UnixMilli())
	if err != nil {
		return 0, fmt.Errorf("store: create host: %w", taken(err))
	}
	return res.LastInsertId()
}

// UpdateHost changes a host's name and addresses, and with them the address
// of every service on it. This machine has neither.
func (db *DB) UpdateHost(ctx context.Context, h Host) error {
	res, err := db.ExecContext(ctx, `UPDATE launcher_hosts SET name = ?, addresses = ?, updated_at = ? WHERE id = ? AND self = 0`,
		h.Name, list(h.Addresses), time.Now().UnixMilli(), h.ID)
	if err != nil {
		return fmt.Errorf("store: update host: %w", taken(err))
	}
	return oneRow(res)
}

// DeleteHost removes a host that no service uses.
func (db *DB) DeleteHost(ctx context.Context, id int64) error {
	return db.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM homepage_tiles WHERE host_id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrInUse
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM launcher_hosts WHERE id = ? AND self = 0`, id)
		if err != nil {
			return err
		}
		return oneRow(res)
	})
}

// place finds the host a is on, or makes one named after it.
func place(ctx context.Context, tx *sql.Tx, a Address) (id int64, selfName string, err error) {
	hosts, err := readHosts(ctx, tx)
	if err != nil {
		return 0, "", err
	}
	self := SelfHost(a.Host)
	names := map[string]bool{}
	for _, h := range hosts {
		if self && h.Self {
			if a.Host == "127.0.0.1" {
				return h.ID, "", nil
			}
			return h.ID, a.Host, nil
		}
		if slices.ContainsFunc(h.Addresses, func(x string) bool { return sameHost(x, a.Host) }) {
			return h.ID, "", nil
		}
		names[h.Name] = true
	}
	host := strings.ToLower(a.Host)
	name := host
	for n := 2; names[name]; n++ {
		name = host + " " + strconv.Itoa(n)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO launcher_hosts (name, addresses, updated_at) VALUES (?, ?, ?)`, name, list([]string{host}), time.Now().UnixMilli())
	if err != nil {
		return 0, "", err
	}
	id, err = res.LastInsertId()
	return id, "", err
}

// dropBareHost deletes host id when no service is left on it and the user
// never touched it: it still has the name place gave it.
func dropBareHost(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM launcher_hosts WHERE id = ? AND self = 0 AND addresses = json_array(name)
		AND NOT EXISTS (SELECT 1 FROM homepage_tiles WHERE host_id = ?)`, id, id)
	return err
}

var notAlias = lazyre.New(`[^a-z0-9]+`)

// freeAlias is an unused alias like name: "My NAS" gives "my-nas". Names
// without Latin letters or digits give "app-<n>".
func freeAlias(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	base := strings.Trim(notAlias.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 32 {
		base = strings.Trim(base[:32], "-")
	}
	if base == "" {
		base = "app"
	}
	for n := 1; ; n++ {
		s := base
		if n > 1 {
			s += "-" + strconv.Itoa(n)
		}
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM homepage_tiles WHERE alias = ?)`, s).Scan(&used); err != nil || !used {
			return s, err
		}
	}
}

func cardText(c json.RawMessage) string {
	if string(c) == "null" {
		return ""
	}
	return string(c)
}

// save writes every column of t but its position, and drops what nothing
// needs any more.
func saveTile(ctx context.Context, tx *sql.Tx, t Tile) error {
	var icon, alias string
	var oldHost int64
	if err := tx.QueryRowContext(ctx, `SELECT icon, alias, COALESCE(host_id, 0) FROM homepage_tiles WHERE id = ?`, t.ID).Scan(&icon, &alias, &oldHost); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	a, err := SplitAddress(t.URL)
	if err != nil {
		return err
	}
	host, selfName, err := place(ctx, tx, a)
	if err != nil {
		return err
	}
	if t.Alias == "" {
		t.Alias = alias
	}
	if t.Alias == "" {
		if t.Alias, err = freeAlias(ctx, tx, t.Name); err != nil {
			return err
		}
	}
	var parent any
	if t.ParentID != 0 {
		parent = t.ParentID
	}
	if _, err := tx.ExecContext(ctx, `UPDATE homepage_tiles SET name = ?, url = '', description = ?, icon = ?, grp = ?, container = ?,
		health_check = ?, check_port = ?, host_id = ?, scheme = ?, port = ?, path = ?, self_name = ?, more_urls = ?, alias = ?, tags = ?,
		same_tab = ?, pin = ?, parent_id = ?, paused = ?, alert = ?, check_path = ?, check_method = ?, check_codes = ?, check_timeout = ?,
		login_down = ?, size = ?, favourite = ?, hidden = ?, card = ?, updated_at = ?,
		cert_sha = CASE WHEN host_id IS ? AND scheme = ? AND port = ? THEN cert_sha ELSE '' END WHERE id = ?`,
		t.Name, t.Description, t.Icon, t.Group, t.Container, t.HealthCheck, t.CheckPort, host, a.Scheme, a.Port, a.Path, selfName,
		list(t.MoreURLs), t.Alias, list(t.Tags), t.SameTab, t.Pin, parent, t.Paused, t.Alert, t.CheckPath, t.CheckMethod, t.CheckCodes,
		t.CheckTimeout, t.LoginDown, t.Size, t.Favourite, t.Hidden, cardText(t.Card), time.Now().UnixMilli(), host, a.Scheme, a.Port, t.ID); err != nil {
		return taken(err)
	}
	if oldHost != 0 && oldHost != host {
		if err := dropBareHost(ctx, tx, oldHost); err != nil {
			return err
		}
	}
	return dropUnusedIcon(ctx, tx, icon)
}

// CreateTile inserts t at the end of the page and returns its ID.
func (db *DB) CreateTile(ctx context.Context, t Tile) (int64, error) {
	err := db.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO homepage_tiles (name, url, health_check, position, updated_at)
			VALUES (?, '', 0, (SELECT COALESCE(MAX(position), 0) + 1 FROM homepage_tiles), 0)`, t.Name)
		if err != nil {
			return err
		}
		if t.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return saveTile(ctx, tx, t)
	})
	if err != nil {
		return 0, fmt.Errorf("store: create tile: %w", err)
	}
	return t.ID, nil
}

// UpdateTile replaces tile t.ID and deletes an uploaded icon it no longer
// uses. Its position stays, and so does an accepted certificate while host,
// scheme and port are the same.
func (db *DB) UpdateTile(ctx context.Context, t Tile) error {
	return db.inTx(ctx, func(tx *sql.Tx) error { return saveTile(ctx, tx, t) })
}

// SetTileCert remembers the certificate the user accepted for tile id, or
// forgets it with "".
func (db *DB) SetTileCert(ctx context.Context, id int64, sha string) error {
	res, err := db.ExecContext(ctx, `UPDATE homepage_tiles SET cert_sha = ?, updated_at = ? WHERE id = ?`, sha, time.Now().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("store: tile certificate: %w", err)
	}
	return oneRow(res)
}

// DeleteTile deletes tile id and an uploaded icon no other tile uses.
func (db *DB) DeleteTile(ctx context.Context, id int64) error {
	return db.inTx(ctx, func(tx *sql.Tx) error {
		var icon string
		var host int64
		if err := tx.QueryRowContext(ctx, `SELECT icon, COALESCE(host_id, 0) FROM homepage_tiles WHERE id = ?`, id).Scan(&icon, &host); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM homepage_tiles WHERE id = ?`, id); err != nil {
			return err
		}
		if err := dropBareHost(ctx, tx, host); err != nil {
			return err
		}
		return dropUnusedIcon(ctx, tx, icon)
	})
}

// adoptTiles splits the addresses of tiles made before the Launcher. It runs
// at every start and finds nothing to do after the first. An address it
// cannot read stays as it is, and the tile keeps opening it.
func (db *DB) adoptTiles(ctx context.Context) error {
	err := db.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, url FROM homepage_tiles WHERE host_id IS NULL AND url != '' ORDER BY position, id`)
		if err != nil {
			return err
		}
		var old []Tile
		for rows.Next() {
			var t Tile
			if err := rows.Scan(&t.ID, &t.Name, &t.URL); err != nil {
				_ = rows.Close()
				return err
			}
			old = append(old, t)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, t := range old {
			a, err := SplitAddress(t.URL)
			if err != nil {
				continue
			}
			host, selfName, err := place(ctx, tx, a)
			if err != nil {
				return err
			}
			alias, err := freeAlias(ctx, tx, t.Name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE homepage_tiles SET url = '', host_id = ?, scheme = ?, port = ?, path = ?, self_name = ?, alias = ? WHERE id = ?`,
				host, a.Scheme, a.Port, a.Path, selfName, alias, t.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: move the tiles to the launcher: %w", err)
	}
	return nil
}

// LayoutKey is the setting with the Launcher's pages and groups.
const LayoutKey = "launcher.layout"

// SaveLayout stores the pages and groups (valid JSON) and where each service
// stands, all or nothing. Of a tile only ID, Group, Size, Favourite and
// Hidden are read; the order is theirs. A service that is not listed keeps
// its place behind the others, and one that is gone is skipped.
func (db *DB) SaveLayout(ctx context.Context, layout json.RawMessage, tiles []Tile) error {
	err := db.inTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, LayoutKey, string(layout), now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE homepage_tiles SET position = position + ?`, len(tiles)); err != nil {
			return err
		}
		for i, t := range tiles {
			if _, err := tx.ExecContext(ctx, `UPDATE homepage_tiles SET position = ?, grp = ?, size = ?, favourite = ?, hidden = ?, updated_at = ? WHERE id = ?`,
				i+1, t.Group, t.Size, t.Favourite, t.Hidden, now, t.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: save layout: %w", err)
	}
	return nil
}

// CountOpen notes that the user opened tile id.
func (db *DB) CountOpen(ctx context.Context, id int64) error {
	res, err := db.ExecContext(ctx, `UPDATE homepage_tiles SET opens = opens + 1, opened_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("store: count open: %w", err)
	}
	return oneRow(res)
}

// ClearOpens forgets every count.
func (db *DB) ClearOpens(ctx context.Context) error {
	_, err := db.ExecContext(ctx, `UPDATE homepage_tiles SET opens = 0, opened_at = 0`)
	return err
}

// SetBackground stores the picture behind the Launcher, or removes it when
// data is nil.
func (db *DB) SetBackground(ctx context.Context, sha string, data []byte) error {
	q, args := `DELETE FROM launcher_background`, []any(nil)
	if data != nil {
		q, args = `INSERT INTO launcher_background (id, sha, data) VALUES (1, ?, ?) ON CONFLICT (id) DO UPDATE SET sha = excluded.sha, data = excluded.data`, []any{sha, data}
	}
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("store: background: %w", err)
	}
	return nil
}

// Background returns the picture behind the Launcher, or ErrNotFound.
func (db *DB) Background(ctx context.Context) (sha string, data []byte, err error) {
	err = db.QueryRowContext(ctx, `SELECT sha, data FROM launcher_background`).Scan(&sha, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return sha, data, err
}

// BackgroundSHA names the picture without reading it; "" for none.
func (db *DB) BackgroundSHA(ctx context.Context) (string, error) {
	var sha string
	err := db.QueryRowContext(ctx, `SELECT sha FROM launcher_background`).Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return sha, err
}

func dropUnusedIcon(ctx context.Context, tx *sql.Tx, icon string) error {
	sha, ok := strings.CutPrefix(icon, "upload:")
	if !ok {
		return nil
	}
	_, err := tx.ExecContext(ctx,
		`DELETE FROM homepage_icons WHERE sha = ? AND NOT EXISTS (SELECT 1 FROM homepage_tiles WHERE icon = ?)`, sha, icon)
	return err
}

// PutIcon stores an icon (already checked) under sha; storing the same
// icon twice is fine.
func (db *DB) PutIcon(ctx context.Context, sha, mime string, data []byte) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO homepage_icons (sha, mime, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT (sha) DO NOTHING`,
		sha, mime, data, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("store: put icon: %w", err)
	}
	return nil
}

// Icon returns a stored icon.
func (db *DB) Icon(ctx context.Context, sha string) (mime string, data []byte, err error) {
	err = db.QueryRowContext(ctx, `SELECT mime, data FROM homepage_icons WHERE sha = ?`, sha).Scan(&mime, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return mime, data, err
}

// DropOrphanIcons deletes icons uploaded more than age ago that no tile
// uses (an upload whose form was never saved).
func (db *DB) DropOrphanIcons(ctx context.Context, age time.Duration) error {
	_, err := db.ExecContext(ctx,
		`DELETE FROM homepage_icons WHERE created_at < ? AND NOT EXISTS
		 (SELECT 1 FROM homepage_tiles WHERE icon = 'upload:' || homepage_icons.sha)`,
		time.Now().Add(-age).UnixMilli())
	return err
}

// inTx runs fn in a transaction, committed if fn returns nil.
func (db *DB) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// NewContainers returns the names that the Launcher has not seen before.
// They stay new until SeeContainers. The first call only learns what is
// there and returns none.
func (db *DB) NewContainers(ctx context.Context, names []string) ([]string, error) {
	var out []string
	err := db.inTx(ctx, func(tx *sql.Tx) error {
		var known int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM launcher_seen`).Scan(&known); err != nil {
			return err
		}
		if known == 0 { // '' marks that the first look was had
			names = append([]string{""}, names...)
		}
		for _, n := range names {
			var there bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM launcher_seen WHERE container = ?)`, n).Scan(&there); err != nil {
				return err
			}
			if there {
				continue
			}
			if known > 0 {
				out = append(out, n)
				continue // until the user answers
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO launcher_seen (container, seen_at) VALUES (?, ?)`, n, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: seen containers: %w", err)
	}
	return out, nil
}

// SeeContainers remembers containers, so that they are not suggested again.
func (db *DB) SeeContainers(ctx context.Context, names []string) error {
	return db.inTx(ctx, func(tx *sql.Tx) error {
		for _, n := range names {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO launcher_seen (container, seen_at) VALUES (?, ?)`, n, time.Now().UnixMilli()); err != nil {
				return fmt.Errorf("store: seen containers: %w", err)
			}
		}
		return nil
	})
}
