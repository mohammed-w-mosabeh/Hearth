package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// oldDB makes a database as the last release (migrations up to 0036) left it.
func oldDB(t *testing.T) (string, *DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "h.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	entries, _ := fs.ReadDir(migrationFiles, ".")
	for _, e := range entries {
		if e.Name() < "0037" {
			b, _ := fs.ReadFile(migrationFiles, e.Name())
			before[e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	d := &DB{DB: db}
	if err := d.migrate(context.Background(), before); err != nil {
		t.Fatal(err)
	}
	return path, d
}

// Every tile of the last release is there after the update, with the same
// name, link, check, icon, group, container and place.
func TestTilesBecomeServices(t *testing.T) {
	path, old := oldDB(t)
	ctx := context.Background()
	rows := []struct {
		name, url, icon, grp, container string
		check                           bool
		port                            int
	}{
		{"Jellyfin", "http://192.168.1.20:8096/web/index.html#!/home", "builtin:film", "Media", "", true, 0},
		{"NAS", "https://nas.local", "", "", "", true, 445},
		{"NAS", "HTTPS://NAS.local:5001/?a=1&b=%20x", "", "", "", false, 0},
		{"Local", "http://localhost:3000", "", "Dev", "grafana", true, 0},
		{"Loop", "http://127.0.0.1:3000/", "", "Dev", "", true, 0},
		{"Six", "http://[::1]:9000/", "", "", "", true, 0},
		{"Proxy", "http://app.localhost/", "", "", "", true, 0},
		{"بيتي", "http://[fd00::5]:8123/x?y#z", "", "", "", true, 0},
		{"Odd", "http://169.254.1.1/", "", "", "", true, 0},
	}
	for i, r := range rows {
		if _, err := old.ExecContext(ctx, `INSERT INTO homepage_tiles (name, url, icon, grp, container, health_check, check_port, position, updated_at) VALUES (?,?,?,?,?,?,?,?,0)`,
			r.name, r.url, r.icon, r.grp, r.container, r.check, r.port, len(rows)-i); err != nil {
			t.Fatal(err)
		}
	}
	_ = old.Close()
	for range 2 { // the second start finds nothing to do
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		tiles, err := db.Tiles(ctx)
		if err != nil || len(tiles) != len(rows) {
			t.Fatalf("%d tiles, %v", len(tiles), err)
		}
		aliases := map[string]bool{}
		for i, r := range rows {
			x := tiles[len(rows)-1-i]
			want := r.url
			if r.url == "HTTPS://NAS.local:5001/?a=1&b=%20x" {
				want = "https://nas.local:5001/?a=1&b=%20x" // case of a host and scheme means nothing
			}
			if x.Name != r.name || x.URL != want || x.Icon != r.icon || x.Group != r.grp || x.Container != r.container || x.HealthCheck != r.check || x.CheckPort != r.port {
				t.Errorf("%+v became %+v", r, x)
			}
			if x.Alias == "" || aliases[x.Alias] || x.Alert || x.Paused {
				t.Errorf("%+v", x)
			}
			aliases[x.Alias] = true
		}
		hosts, _ := db.Hosts(ctx)
		if len(hosts) != 5 || !hosts[0].Self { // this machine, 192.168.1.20, nas.local, fd00::5, 169.254.1.1
			t.Errorf("hosts %+v", hosts)
		}
		_ = db.Close()
	}
}

func TestHostMovesItsServices(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	a, err := db.CreateTile(ctx, Tile{Name: "A", URL: "http://10.0.0.5:81/x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateTile(ctx, Tile{Name: "B", URL: "https://10.0.0.5/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateTile(ctx, Tile{Name: "C", URL: "http://127.0.0.1/", MoreURLs: []string{"https://c.example/"}, Tags: []string{"t"}}); err != nil {
		t.Fatal(err)
	}
	hosts, _ := db.Hosts(ctx)
	if len(hosts) != 2 {
		t.Fatalf("%+v", hosts)
	}
	h := hosts[1]
	h.Name, h.Addresses = "NAS", []string{"192.168.7.9", "nas.tail"}
	if err := db.UpdateHost(ctx, h); err != nil {
		t.Fatal(err)
	}
	tiles, _ := db.Tiles(ctx)
	if tiles[0].URL != "http://192.168.7.9:81/x" || len(tiles[0].URLs) != 2 || tiles[0].URLs[1] != "http://nas.tail:81/x" || tiles[1].URL != "https://192.168.7.9/" {
		t.Fatalf("%+v", tiles)
	}
	if len(tiles[2].URLs) != 2 || tiles[2].URLs[1] != "https://c.example/" || tiles[2].Tags[0] != "t" {
		t.Fatalf("%+v", tiles[2])
	}
	// This machine cannot be changed or deleted, and a host in use neither.
	if err := db.UpdateHost(ctx, Host{ID: hosts[0].ID, Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if err := db.DeleteHost(ctx, hosts[0].ID); !errors.Is(err, ErrInUse) {
		t.Error(err)
	}
	if err := db.DeleteHost(ctx, h.ID); !errors.Is(err, ErrInUse) {
		t.Error(err)
	}
	// A host the user named stays when its services go.
	for _, x := range tiles[:2] {
		if err := db.DeleteTile(ctx, x.ID); err != nil {
			t.Fatal(err)
		}
	}
	if hosts, _ = db.Hosts(ctx); len(hosts) != 2 {
		t.Fatalf("%+v", hosts)
	}
	if err := db.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteTile(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

func TestServiceFields(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	a, _ := db.CreateTile(ctx, Tile{Name: "My NAS!", URL: "https://a.lan/", Pin: 1})
	b, err := db.CreateTile(ctx, Tile{Name: "My nas", URL: "http://b.lan/", ParentID: a})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := db.CreateTile(ctx, Tile{Name: "صور", URL: "http://b.lan/"})
	get := func(id int64) Tile {
		tiles, err := db.Tiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range tiles {
			if x.ID == id {
				return x
			}
		}
		t.Fatalf("no tile %d", id)
		return Tile{}
	}
	if get(a).Alias != "my-nas" || get(b).Alias != "my-nas-2" || get(c).Alias != "app" {
		t.Fatalf("%q %q %q", get(a).Alias, get(b).Alias, get(c).Alias)
	}
	x := get(c)
	x.Alias = "my-nas"
	if err := db.UpdateTile(ctx, x); !errors.Is(err, ErrTaken) {
		t.Error(err)
	}
	x.Alias, x.Pin = "", 1
	if err := db.UpdateTile(ctx, x); !errors.Is(err, ErrTaken) {
		t.Error(err)
	}
	x.Pin = 0
	x.Name = "Pictures"
	if err := db.UpdateTile(ctx, x); err != nil || get(c).Alias != "app" {
		t.Error("a saved alias changed by itself", err, get(c).Alias)
	}
	// An accepted certificate belongs to one host, scheme and port.
	sha := "ab"
	if err := db.SetTileCert(ctx, a, sha); err != nil {
		t.Fatal(err)
	}
	x = get(a)
	x.URL, x.CertSHA = "https://a.lan/other", "forged"
	if err := db.UpdateTile(ctx, x); err != nil || get(a).CertSHA != sha {
		t.Error(err, get(a).CertSHA)
	}
	x.URL = "https://a.lan:444/"
	if err := db.UpdateTile(ctx, x); err != nil || get(a).CertSHA != "" {
		t.Error(err, get(a).CertSHA)
	}
	if err := db.SetTileCert(ctx, 999, sha); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	// Moving the only service off a host nobody named removes the host.
	x.URL = "https://new.lan/"
	if err := db.UpdateTile(ctx, x); err != nil {
		t.Fatal(err)
	}
	hosts, _ := db.Hosts(ctx)
	for _, h := range hosts {
		if h.Name == "a.lan" {
			t.Error("a.lan is still there")
		}
	}
	// A helper outlives its app.
	if err := db.DeleteTile(ctx, a); err != nil || get(b).ParentID != 0 {
		t.Error(err, get(b).ParentID)
	}
	if _, err := db.CreateHost(ctx, Host{Name: "b.lan", Addresses: []string{"1.2.3.4"}}); !errors.Is(err, ErrTaken) {
		t.Error(err)
	}
	// A new address whose name is taken by another host still gets one.
	if err := db.UpdateHost(ctx, Host{ID: get(b).HostID, Name: "z.lan", Addresses: []string{"b.lan"}}); err != nil {
		t.Fatal(err)
	}
	if id, err := db.CreateTile(ctx, Tile{Name: "Z", URL: "http://z.lan/"}); err != nil || get(id).URL != "http://z.lan/" || get(id).HostID == get(b).HostID {
		t.Error(err)
	}
}

func FuzzSplitAddress(f *testing.F) {
	for _, s := range []string{"http://a.lan:80/x?y#z", "https://[::1]:9/", "http://[fe80::1%25eth0]/", "http://a", "HTTP://A?x", "ssh://h", "http://u@h/", "http://a:0/", "http://a:/", "A://::1", "A00://%25"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		a, err := SplitAddress(s)
		if err != nil {
			return
		}
		b, err := SplitAddress(a.String())
		if err != nil || a != b {
			t.Fatalf("%q gave %+v, whose text %q gives %+v (%v)", s, a, a.String(), b, err)
		}
	})
}
