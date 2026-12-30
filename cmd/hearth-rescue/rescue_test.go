package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

type box struct {
	*rescue
	out bytes.Buffer
	dir string
}

// console is a machine of files; answers are typed one after another.
func console(t *testing.T, answers ...string) *box {
	t.Helper()
	b := &box{dir: t.TempDir()}
	at := func(p string) string { return filepath.Join(b.dir, p) }
	for n, c := range map[string]string{"etc/app.conf": "one\n", "etc/other.conf": "x\n", "root/boot/grub/grub.cfg": "", "run/x": ""} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(at(n)), 0o750), os.WriteFile(at(n), []byte(c), 0o644)); err != nil { // #nosec G306 -- what only root can read is not kept in the history
			t.Fatal(err)
		}
	}
	b.rescue = &rescue{in: bufio.NewScanner(strings.NewReader(strings.Join(answers, "\n") + "\n")), out: &b.out, etc: at("etc"),
		full:  &fullpoint.Maker{Store: fullpoint.Open(at("points")), Machine: &fullpoint.Machine{Root: at("root")}},
		light: points.Open(at("points")), config: &confhist.Store{Dir: at("confhist")}, restart: func() error { return errors.New("restarted") }}
	return b
}

func (b *box) put(t *testing.T, path, content string) {
	t.Helper()
	p := filepath.Join(b.dir, path)
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o750), os.WriteFile(p, []byte(content), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func TestMenu(t *testing.T) {
	b := console(t, "1", "3", "9", "", "5", "no", "0")
	if err := b.run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	s := b.out.String()
	for _, want := range []string{"HEARTH RESCUE", "There are no restore points.", "It did not work", "Nothing was changed.", "0  Leave"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is not in\n%s", want, s)
		}
	}
	if strings.Contains(s, "cut off") {
		t.Error("it speaks of a restore that was cut off")
	}
	for _, r := range s {
		if r != '\n' && (r < ' ' || r > '~') {
			t.Fatalf("%q cannot be shown on every console", r)
		}
	}
	b = console(t, "5", "YES")
	if err := b.run(t.Context(), nil); err == nil || err.Error() != "restarted" {
		t.Error(err)
	}
	b = console(t)
	if err := b.run(t.Context(), nil); !errors.Is(err, io.EOF) {
		t.Errorf("no more input: %v", err)
	}
}

func TestCutOff(t *testing.T) {
	b := console(t, "4", "yes", "0")
	b.put(t, "points/full-restoring.json", `{"point":"20261223T100000Z-abcdef","began":1798000000000,"boot":"x"}`)
	if err := b.run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if s := b.out.String(); !strings.Contains(s, "!! Going back to a restore point was cut off") || !strings.Contains(s, "4  Finish the restore") || !strings.Contains(s, "Nothing was changed.") {
		t.Error(s)
	}
	if b.full.Store.Restoring() == nil {
		t.Error("it was forgotten")
	}
	if err := console(t).run(t.Context(), []string{"finish"}); err == nil {
		t.Error("nothing was cut off")
	}
}

func TestList(t *testing.T) {
	b := console(t)
	p, _ := json.Marshal(fullpoint.Point{ID: "20261223T100000Z-abcdef", Time: 1798020000000, Trigger: points.ByUpdate, Provider: fullpoint.ByCopy, Note: "\x1b[2J"})
	b.put(t, "points/fulls/20261223T100000Z-abcdef.json", string(p))
	if err := b.run(t.Context(), []string{"list"}); err != nil {
		t.Fatal(err)
	}
	if s := b.out.String(); !strings.Contains(s, "   1  2026-12-23") || !strings.Contains(s, "before an update (whole system)") {
		t.Error(s)
	}
	for _, args := range [][]string{{"restore"}, {"restore", "2"}, {"show", "../x"}, {"format"}, {"restore", "1", "2"}} {
		if err := b.run(t.Context(), args); err == nil {
			t.Errorf("%q", args)
		}
	}
}

func TestUndoConfig(t *testing.T) {
	b := console(t, "1", "YES")
	take := &confhist.Taker{Store: b.config, Etc: b.etc}
	if _, err := take.Take(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.put(t, "etc/app.conf", "broken\n")
	if err := b.run(t.Context(), []string{"config"}); err != nil {
		t.Fatal(err, b.out.String())
	}
	if c, _ := os.ReadFile(filepath.Join(b.etc, "app.conf")); string(c) != "one\n" {
		t.Errorf("%q\n%s", c, b.out.String())
	}
	if c, _ := os.ReadFile(filepath.Join(b.etc, "other.conf")); string(c) != "x\n" {
		t.Errorf("another file was changed: %q", c)
	}
	b = console(t, "1", "no")
	take = &confhist.Taker{Store: b.config, Etc: b.etc}
	if _, err := take.Take(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.put(t, "etc/app.conf", "two\n")
	if err := b.run(t.Context(), []string{"config"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := os.ReadFile(filepath.Join(b.etc, "app.conf")); string(c) != "two\n" {
		t.Errorf("undone without YES: %q", c)
	}
}

func TestPlain(t *testing.T) {
	if s := plain("a\x1b[31m\u202eb\r\nc"); s != "a?[31m?b?\nc" {
		t.Errorf("%q", s)
	}
	if size(1) != "1 MB" || size(3<<30) != "3.0 GB" {
		t.Error("sizes")
	}
}
