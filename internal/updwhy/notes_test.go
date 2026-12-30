package updwhy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

func pack(t *testing.T, files map[string]string) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for n, s := range files {
		data := []byte(s)
		if strings.HasSuffix(n, ".gz") {
			var z bytes.Buffer
			g := gzip.NewWriter(&z)
			_, _ = g.Write(data)
			_ = g.Close()
			data = z.Bytes()
		}
		if err := w.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Size: int64(len(data)), Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close()
	return &b
}

func TestReadNotes(t *testing.T) {
	n, err := readNotes(pack(t, map[string]string{
		"./usr/share/doc/demo/changelog.Debian.gz": "debian\xff",
		"./usr/share/doc/demo/changelog.gz":        "",
		"./usr/share/doc/demo/NEWS.Debian":         "news",
		"./usr/share/doc/other/NEWS.Debian":        "of another",
		"./etc/demo.conf":                          "x",
	}), "demo")
	if err != nil || n.Changelog != "debian�" || n.News != "news" {
		t.Errorf("%+v %v", n, err)
	}
	// What unpacks without end stops at the limit.
	n, err = readNotes(pack(t, map[string]string{"./usr/share/doc/demo/NEWS.Debian.gz": strings.Repeat("0", 8<<20)}), "demo")
	if err != nil || len(n.News) != maxNotes {
		t.Error(len(n.News), err)
	}
	if _, err := readNotes(strings.NewReader("not a package"), "demo"); err == nil {
		t.Error("no error")
	}
}
