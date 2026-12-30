package homepage

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func picture(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	return img
}

func encode(t testing.TB, format string, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&b, img)
	case "jpeg":
		err = jpeg.Encode(&b, img, nil)
	case "gif":
		err = gif.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// ico builds an icon file with one 2×2 picture of the given depth, whose
// lower left pixel is see-through.
func ico(bits uint16) []byte {
	le := binary.LittleEndian
	dib := make([]byte, 40)
	le.PutUint32(dib, 40)
	le.PutUint32(dib[4:], 2)
	le.PutUint32(dib[8:], 4) // twice the height
	le.PutUint16(dib[14:], bits)
	mask := []byte{0x80, 0, 0, 0, 0, 0, 0, 0} // bottom row first
	switch bits {
	case 32:
		dib = append(dib, 0, 0, 0, 0, 1, 2, 3, 255, 10, 20, 30, 255, 40, 50, 60, 128)
	case 24:
		dib = append(dib, 0, 0, 0, 1, 2, 3, 0, 0, 10, 20, 30, 40, 50, 60, 0, 0)
	case 8, 4, 1:
		pal := make([]byte, 4<<bits)
		copy(pal, []byte{30, 20, 10, 0, 60, 50, 40, 0})
		dib = append(dib, pal...)
		row := map[uint16][]byte{8: {0, 1, 0, 0}, 4: {0x01, 0, 0, 0}, 1: {0x40, 0, 0, 0}}[bits]
		dib = append(append(dib, row...), row...)
	}
	dib = append(dib, mask...)
	return icoOf(dib)
}

func icoOf(data []byte) []byte {
	b := []byte{0, 0, 1, 0, 1, 0, 2, 2, 0, 0, 1, 0, 32, 0}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data))) // #nosec G115 -- a test picture of a few bytes
	b = binary.LittleEndian.AppendUint32(b, 22)
	return append(b, data...)
}

func TestIconFormats(t *testing.T) {
	for name, b := range map[string][]byte{
		"jpeg": encode(t, "jpeg", picture(16, 16)), "gif": encode(t, "gif", picture(16, 16)), "ico with png": icoOf(encode(t, "png", picture(16, 16))),
		"ico 1": ico(1), "ico 4": ico(4), "ico 8": ico(8), "ico 24": ico(24), "ico 32": ico(32),
	} {
		mime, out, err := CheckIcon(b)
		if err != nil || mime != "image/png" {
			t.Errorf("%s: %s %v", name, mime, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.HasPrefix(name, "ico ") && img.Bounds().Dx() == 2 {
			if _, _, _, a := img.At(0, 1).RGBA(); a != 0 {
				t.Errorf("%s: the see-through pixel has alpha %d", name, a)
			}
			if _, _, _, a := img.At(1, 1).RGBA(); a != 0xffff {
				t.Errorf("%s: a solid pixel has alpha %d", name, a)
			}
		}
	}
	if got := decodeDIB(ico(24)[22:]).At(0, 0); got != (color.NRGBA{R: 30, G: 20, B: 10, A: 255}) {
		t.Errorf("upper left: %v", got)
	}
	bomb := encode(t, "png", image.NewGray(image.Rect(0, 0, 3000, 3000)))
	for name, b := range map[string][]byte{"bomb": bomb, "bomb in ico": icoOf(bomb), "cut": ico(32)[:50], "not an icon": {0, 0, 1, 0, 255, 255}} {
		if _, _, err := CheckIcon(b); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestBackground(t *testing.T) {
	for _, f := range []string{"png", "jpeg"} {
		out, err := CheckBackground(append(encode(t, f, picture(64, 40)), "<script>EXIF</script>"...))
		if err != nil || !isJPEG(out) || bytes.Contains(out, []byte("script")) {
			t.Errorf("%s: %v", f, err)
		}
	}
	for name, b := range map[string][]byte{"empty": nil, "svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), "too large": encode(t, "png", image.NewGray(image.Rect(0, 0, 2000, 1200)))} {
		if _, err := CheckBackground(b); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	x := newAPI(t)
	if rec := x.do("PUT", "/background", string(encode(t, "png", picture(64, 40)))); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	if b := x.do("GET", "/background", "").Body.String(); !strings.Contains(b, "data:image/jpeg;base64,") {
		t.Fatal(b)
	}
	if rec := x.do("PUT", "/background", "nothing"); rec.Code != http.StatusBadRequest {
		t.Fatal(rec.Code)
	}
	if rec := x.do("DELETE", "/background", ""); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code)
	}
	if rec := x.do("GET", "/background", ""); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

func TestLayoutAPI(t *testing.T) {
	x := newAPI(t)
	a := itoa(create(t, x.db, store.Tile{Name: "A", URL: "http://a/"}))
	b := itoa(create(t, x.db, store.Tile{Name: "B", URL: "http://b/"}))
	for _, bad := range []string{
		``, `{}{}`, `{"pages":["x","x"]}`, `{"services":[{"id":` + a + `,"group":"Gone"}]}`, `{"services":[{"id":` + a + `},{"id":` + a + `}]}`,
		`{"services":[{"id":0}]}`, `{"services":[{"id":` + a + `,"size":"huge"}]}`, `{"services":[{"id":` + a + `,"url":"http://evil/"}]}`,
	} {
		if rec := x.do("PUT", "/layout", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	want := `{"pages":["Home","Media"],"groups":[{"name":"G","page":"Media","parent":"","colour":"blue","collapsed":true}],"services":[{"id":` + b + `,"group":"G","size":"compact","favourite":true,"hidden":false},{"id":` + a + `,"group":"","size":"","favourite":false,"hidden":true}]}`
	if rec := x.do("PUT", "/layout", want); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code, rec.Body)
	}
	var got struct {
		Services []store.Tile
		Layout   api.LauncherLayout
	}
	_ = json.Unmarshal(x.do("GET", "", "").Body.Bytes(), &got)
	if len(got.Layout.Pages) != 2 || got.Layout.Groups[0].Colour != "blue" || got.Services[0].Name != "B" || got.Services[0].Group != "G" || got.Services[0].URL != "http://b/" || !got.Services[1].Hidden {
		t.Fatalf("%+v", got)
	}
	if rec := x.do("POST", "/services/"+a+"/opened", ""); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code)
	}
	if rec := x.do("POST", "/services/99/opened", ""); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
	if rec := x.do("DELETE", "/uses", ""); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code)
	}
}

func TestIconLinks(t *testing.T) {
	body := `<LINK rel="shortcut icon" href='/a.ico'><link href=/b.svg rel=icon type=image/svg+xml><link rel="icon" sizes="32x32" href="c.png">
		<link rel="apple-touch-icon" href="/touch.png?v=1&amp;x=2"><link rel="icon" href="https://evil.example/x.png"><link rel="icon" href="//evil.example/y.png">
		<link rel="icon" href="javascript:alert(1)"><link rel="icon" href="data:image/png;base64,AA"><link rel=stylesheet href=/x.css>`
	got := iconLinks("http://nas.lan:81/app/", []byte(body))
	want := []string{"http://nas.lan:81/b.svg", "http://nas.lan:81/touch.png?v=1&x=2", "http://nas.lan:81/app/c.png", "http://nas.lan:81/favicon.ico"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The look brings the app's own icon, from its own address only.
func TestLookFindsTheIcon(t *testing.T) {
	x := newAPI(t)
	x.f.names["nas.lan"] = []string{"10.0.0.1"}
	x.f.serve("10.0.0.1:80", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<title>My notes</title><link rel="icon" href="/moved.png"><link rel="icon" href="/icon.svg">`))
		case "/icon.svg":
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script><image href="http://evil.example/x"/><circle r="4"/></svg>`))
		case "/moved.png":
			http.Redirect(w, r, "http://169.254.169.254/x.png", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	var f Found
	_ = json.Unmarshal(x.do("POST", "/look", `{"address":"nas.lan"}`).Body.Bytes(), &f)
	if f.Name != "My notes" || !strings.HasPrefix(f.Icon, "upload:") || !strings.HasPrefix(f.IconData, "data:image/svg+xml;base64,") {
		t.Fatalf("%+v", f)
	}
	_, svg, err := x.db.Icon(context.Background(), strings.TrimPrefix(f.Icon, "upload:"))
	if err != nil || strings.Contains(string(svg), "script") || strings.Contains(string(svg), "evil") || strings.Contains(string(svg), "onload") {
		t.Fatalf("%s %v", svg, err)
	}
	for _, d := range x.f.dials {
		if !strings.HasPrefix(d, "10.0.0.1:") {
			t.Errorf("connected to %s", d)
		}
	}
}

func TestCollection(t *testing.T) {
	f := newFarm()
	f.names["icons.lan"] = []string{"10.0.0.9"}
	webp := append([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), make([]byte, 8)...)
	var asked []string
	f.serve("10.0.0.9:80", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/tree.json":
			_, _ = w.Write([]byte(`{"png":["jellyfin.png"],"webp":["my-jellyfin.webp","jellyfin.webp","jellyfin-light.webp","../../etc/passwd.webp","broken-jellyfin.webp","plex.webp"]}`))
		case "/webp/broken-jellyfin.webp":
			_, _ = w.Write([]byte("<html>"))
		default:
			_, _ = w.Write(webp)
		}
	}))
	dir := filepath.Join(t.TempDir(), "icons")
	c := NewCollection(f.dialer(), dir)
	c.Base = "http://icons.lan/"
	names := func(q string) []string {
		list, err := c.Search(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, x := range list {
			out = append(out, x.Name)
		}
		return out
	}
	want := []string{"jellyfin", "jellyfin-light", "my-jellyfin"}
	if got := names("Jellyfin"); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got := names("../../etc/passwd"); len(got) != 0 {
		t.Fatal(got)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatal(st, err)
	}
	f.close("10.0.0.9:80") // no network: what was seen before is still there
	n := len(asked)
	if got := names("jellyfin"); !slices.Equal(got, want) || len(asked) != n {
		t.Fatal(got, len(asked)-n)
	}
	if got := names("plex"); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := NewCollection(f.dialer(), t.TempDir()).Search(context.Background(), "x"); err == nil {
		t.Fatal("no list and no network, and no error")
	}
}

func TestWeather(t *testing.T) {
	f := newFarm()
	f.names["sky.lan"] = []string{"10.0.0.9"}
	n, answer := 0, `{"current":{"temperature_2m":21.5,"weather_code":3,"is_day":1},"daily":{"temperature_2m_max":[25],"temperature_2m_min":[12]}}`
	f.serve("10.0.0.9:80", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if r.URL.Path == "/places" {
			_, _ = w.Write([]byte(`{"results":[{"name":"Amman","admin1":"Amman","country":"Jordan","latitude":31.95,"longitude":35.93},{"name":"x\u0000","latitude":0,"longitude":0},{"name":"Far","latitude":900,"longitude":0}]}`))
			return
		}
		if q := r.URL.Query(); q.Get("latitude") != "31.95" || q.Get("temperature_unit") != "celsius" {
			t.Errorf("%s", r.URL)
		}
		_, _ = w.Write([]byte(answer))
	}))
	w := NewWeather(f.dialer())
	w.Places, w.Forecast = "http://sky.lan/places", "http://sky.lan/now"
	ctx := context.Background()
	places, err := w.Find(ctx, "Amman & more", "en")
	if err != nil || len(places) != 1 || places[0].Name != "Amman, Jordan" {
		t.Fatalf("%+v %v", places, err)
	}
	places[0].Lat = 31.9512345
	got, err := w.Now(ctx, places[0])
	if err != nil || got.Temperature != 21.5 || got.High != 25 || !got.Day {
		t.Fatalf("%+v %v", got, err)
	}
	was := n
	if _, _ = w.Now(ctx, places[0]); n != was {
		t.Error("asked again within half an hour")
	}
	w.last.Time -= weatherAge.Milliseconds() + 1
	answer = `{"error":true}`
	if old, err := w.Now(ctx, places[0]); err == nil || old.Temperature != 21.5 {
		t.Fatalf("a failure keeps the last value: %+v %v", old, err)
	}
}

func FuzzDecodeICO(f *testing.F) {
	for _, bits := range []uint16{1, 4, 8, 24, 32} {
		f.Add(ico(bits))
	}
	f.Add(icoOf(encode(f, "png", picture(4, 4))))
	f.Fuzz(func(t *testing.T, b []byte) {
		if img, err := decodeICO(b); err == nil && img.Bounds().Dx()*img.Bounds().Dy() > maxIconPixels {
			t.Fatal("too large")
		}
	})
}

func FuzzIconLinks(f *testing.F) {
	f.Add(`<link rel=icon href="/x.png" sizes=32x32>`)
	f.Add(`<link rel="icon" href="http://a.lan@evil/">`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, u := range iconLinks("http://nas.lan:81/x/", []byte(s)) {
			if !strings.HasPrefix(u, "http://nas.lan:81/") {
				t.Fatalf("%q", u)
			}
		}
	})
}

func FuzzLayout(f *testing.F) {
	f.Add([]byte(`{"pages":["Home"],"groups":[{"name":"G","page":"Home","parent":"","colour":"blue","collapsed":true}],"services":[{"id":1,"group":"G","size":"icon","favourite":true,"hidden":false}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		raw, tiles, err := readLayout(b)
		if err != nil {
			return
		}
		if api.ValidateSetting(store.LayoutKey, raw) != nil || len(tiles) > MaxServices {
			t.Fatalf("%s", raw)
		}
	})
}

func FuzzOutsideAnswers(f *testing.F) {
	f.Add([]byte(`{"current":{"temperature_2m":1},"daily":{"temperature_2m_max":[1],"temperature_2m_min":[1]},"results":[{"name":"A"}],"webp":["a.webp"]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = parseWeather(b)
		places, _ := parsePlaces(b)
		for _, p := range places {
			raw, _ := json.Marshal(map[string]any{"cards": map[string]any{"weather": p}})
			if err := api.ValidateSetting("launcher", raw); err != nil {
				t.Fatalf("a place that cannot be saved: %s", raw)
			}
		}
		names, _ := parseIconList(b)
		for _, n := range names {
			if strings.ContainsAny(n, "/.") {
				t.Fatalf("%q", n)
			}
		}
	})
}
