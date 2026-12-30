package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTiles(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	a, err := db.CreateTile(ctx, Tile{Name: "A", URL: "http://a/", HealthCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := db.CreateTile(ctx, Tile{Name: "B", URL: "http://b/", Icon: "upload:s1"})
	c, _ := db.CreateTile(ctx, Tile{Name: "C", URL: "http://c/", Icon: "upload:s1"})
	_ = db.PutIcon(ctx, "s1", "image/png", []byte{1})
	_ = db.PutIcon(ctx, "s1", "image/png", []byte{1}) // twice is fine

	if err := db.SaveLayout(ctx, []byte(`{"pages":[],"groups":[]}`), []Tile{{ID: c, Group: "G", Size: "icon", Favourite: true}, {ID: 999}, {ID: a, Hidden: true}}); err != nil {
		t.Fatal(err)
	}
	ts, _ := db.Tiles(ctx)
	if len(ts) != 3 || ts[0].ID != c || ts[1].ID != a || ts[2].ID != b || !ts[1].HealthCheck || !ts[1].Hidden || ts[0].Group != "G" || ts[0].Size != "icon" || !ts[0].Favourite || ts[0].Icon != "upload:s1" {
		t.Fatalf("order %+v", ts)
	}

	// The shared icon stays until its last tile lets go.
	if err := db.DeleteTile(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Icon(ctx, "s1"); err != nil {
		t.Fatalf("icon dropped while in use: %v", err)
	}
	if err := db.UpdateTile(ctx, Tile{ID: c, Name: "C2", URL: "http://c/", Icon: "builtin:globe"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Icon(ctx, "s1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unused icon kept: %v", err)
	}
	if err := db.DeleteTile(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := db.UpdateTile(ctx, Tile{ID: 999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing update: %v", err)
	}

	_ = db.PutIcon(ctx, "orphan", "image/png", []byte{2})
	_ = db.DropOrphanIcons(ctx, time.Hour)
	if _, _, err := db.Icon(ctx, "orphan"); err != nil {
		t.Fatal("fresh upload dropped")
	}
	_ = db.DropOrphanIcons(ctx, -time.Second)
	if _, _, err := db.Icon(ctx, "orphan"); !errors.Is(err, ErrNotFound) {
		t.Fatal("orphan kept")
	}
}

// A layout is saved whole or not at all.
func TestSaveLayoutIsAtomic(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	a, _ := db.CreateTile(ctx, Tile{Name: "A", URL: "http://a/"})
	b, _ := db.CreateTile(ctx, Tile{Name: "B", URL: "http://b/"})
	if err := db.SaveLayout(ctx, []byte(`{"pages":["X"],"groups":[]}`), []Tile{{ID: b}, {ID: a, Size: "huge"}}); err == nil {
		t.Fatal("a size that does not exist was saved")
	}
	ts, _ := db.Tiles(ctx)
	if _, ok, _ := db.Setting(ctx, LayoutKey); ok || ts[0].ID != a {
		t.Fatalf("half a layout was saved: %+v", ts)
	}
}

func TestOpensAndBackground(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	a, _ := db.CreateTile(ctx, Tile{Name: "A", URL: "http://a/"})
	if err := errors.Join(db.CountOpen(ctx, a), db.CountOpen(ctx, a)); err != nil {
		t.Fatal(err)
	}
	if err := db.CountOpen(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if ts, _ := db.Tiles(ctx); ts[0].Opens != 2 || ts[0].OpenedAt == 0 {
		t.Fatalf("%+v", ts[0])
	}
	_ = db.ClearOpens(ctx)
	if ts, _ := db.Tiles(ctx); ts[0].Opens != 0 || ts[0].OpenedAt != 0 {
		t.Fatalf("%+v", ts[0])
	}
	if sha, err := db.BackgroundSHA(ctx); sha != "" || err != nil {
		t.Fatal(sha, err)
	}
	_ = db.SetBackground(ctx, "s1", []byte{1})
	if err := db.SetBackground(ctx, "s2", []byte{2}); err != nil {
		t.Fatal(err)
	}
	if sha, data, err := db.Background(ctx); sha != "s2" || len(data) != 1 || err != nil {
		t.Fatal(sha, data, err)
	}
	_ = db.SetBackground(ctx, "", nil)
	if _, _, err := db.Background(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
