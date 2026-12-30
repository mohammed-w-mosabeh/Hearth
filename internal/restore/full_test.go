package restore

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
)

func TestFullRoutes(t *testing.T) {
	f := &fake{answer: func(method, _ string) (any, error) {
		switch method {
		case "restore.full.list":
			return fullpoint.List{Restoring: &fullpoint.Restoring{Point: id}}, nil
		case "restore.full.auto":
			return map[string]string{"id": id}, nil
		}
		return map[string]any{}, nil
	}}
	s, h := service(t, f)
	if a := s.Attention(context.Background()); a.Cut {
		t.Error("cut off, before anything was asked")
	}
	if code, body := ask(h, "GET", "/api/v1/restore/full", ""); code != 200 || !strings.Contains(body, `"restoring"`) {
		t.Errorf("%d %s", code, body)
	}
	if a := s.Attention(context.Background()); !a.Cut {
		t.Error("a restore that was cut off is not on Home")
	}
	for _, c := range []struct{ path, body, call string }{
		{"full/ready", `{"place":"ab-12","binds":{"opt":true,"var/lib/flatpak":false}}`, `restore.full.ready {"place":"ab-12","binds":{"opt":true,"var/lib/flatpak":false}}`},
		{"full/auto", `{"op":"update-all","target":"all","light":"` + id + `"}`, `restore.full.auto {"trigger":"update","packages":["app:amd64"],"light":"` + id + `"}`},
		{"full/points/" + id + "/preview", `{}`, `restore.full.preview {"id":"` + id + `"}`},
	} {
		f.calls = nil
		if code, body := ask(h, "POST", "/api/v1/restore/"+c.path, c.body); code != 200 || len(f.calls) != 1 || f.calls[0] != c.call {
			t.Errorf("%s: %d %s %v", c.path, code, body, f.calls)
		}
	}
	f.calls = nil
	for _, c := range [][2]string{
		{"full/ready", `{"place":"../x"}`},
		{"full/ready", `{"binds":{"/opt":true}}`},
		{"full/ready", `{"path":"/"}`},
		{"full/auto", `{"op":"remove","target":"all"}`},
		{"full/auto", `{"op":"update-all","target":"all","light":"x"}`},
		{"full/points/..%2f/preview", `{}`},
	} {
		if code, _ := ask(h, "POST", "/api/v1/restore/"+c[0], c[1]); code != 400 {
			t.Errorf("%v: %d", c, code)
		}
	}
	if len(f.calls) > 0 {
		t.Errorf("the broker was asked: %v", f.calls)
	}
}

func TestFullActions(t *testing.T) {
	out := fullpoint.Outcome{Done: true, Files: 7}
	f := &fake{answer: func(method, _ string) (any, error) {
		if method == "restore.full.rollback" {
			return out, nil
		}
		return map[string]any{"ok": true}, nil
	}}
	_, h := service(t, f)
	act := func(name string, body map[string]any) (int, string) {
		b, _ := json.Marshal(body)
		return ask(h, "POST", "/act/restore/"+name, string(b))
	}
	params := func(kv ...string) map[string]string {
		m := map[string]string{"on": "true", "auto": "false", "keep": "5", "place": "ab-1", "binds": "+opt\n-var/lib/flatpak"}
		for i := 1; i < len(kv); i += 2 {
			m[kv[i-1]] = kv[i]
		}
		return m
	}
	if code, body := act("full-setup", map[string]any{"target": "full", "params": params()}); code != 200 ||
		f.calls[0] != `restore.full.setup {"on":true,"auto":false,"keep":5,"place":"ab-1","binds":{"opt":true,"var/lib/flatpak":false}}` {
		t.Errorf("%d %s %v", code, body, f.calls)
	}
	f.calls = nil
	for _, p := range []map[string]string{params("keep", "0"), params("keep", "99"), params("on", "yes"), params("place", "/dev/sda"), params("binds", "opt"), params("binds", "+/opt"), params("more", "x")} {
		if code, _ := act("full-setup", map[string]any{"target": "full", "params": p}); code != http.StatusBadRequest {
			t.Errorf("%v: %d", p, code)
		}
	}
	back := func(confirm string) (int, string) {
		req := map[string]any{"target": id, "params": map[string]string{"hash": hash}, "preview": true}
		_, body := act("full-rollback", req)
		var p struct {
			Token   string `json:"token"`
			Confirm string `json:"confirm"`
		}
		if json.Unmarshal([]byte(body), &p) != nil || p.Confirm != Confirm || p.Token == "" {
			t.Fatal(body)
		}
		delete(req, "preview")
		req["token"], req["confirm"] = p.Token, confirm
		return act("full-rollback", req)
	}
	if code, _ := back("restore"); code == 200 || len(f.calls) > 0 {
		t.Errorf("went back without the word: %d %v", code, f.calls)
	}
	if code, body := back(Confirm); code != 200 || !strings.Contains(body, `"done":7`) || f.calls[0] != `restore.full.rollback {"hash":"`+hash+`","id":"`+id+`"}` {
		t.Errorf("%d %s %v", code, body, f.calls)
	}
	out = fullpoint.Outcome{Error: "kernel_modules", Detail: "6.12.1"}
	if code, body := back(Confirm); code != http.StatusConflict || !strings.Contains(body, `full_kernel_modules\n6.12.1`) {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := act("full-rollback", map[string]any{"target": id, "params": map[string]string{"hash": "x"}, "preview": true}); code != 400 {
		t.Errorf("a bad hash: %d", code)
	}
	for _, name := range []string{"full-pin", "full-unpin", "full-create"} {
		f.calls = nil
		target := id
		if name == "full-create" {
			target = "full"
		}
		if code, body := act(name, map[string]any{"target": target}); code != 200 || len(f.calls) != 1 {
			t.Errorf("%s: %d %s %v", name, code, body, f.calls)
		}
		if code, _ := act(name, map[string]any{"target": "../../etc"}); code != 400 {
			t.Errorf("%s: a bad target: %d", name, code)
		}
	}
}

// The broker cannot read which start of the machine this is, so hearthd
// compares it with the one in which a restore ended.
func TestRestartIsDue(t *testing.T) {
	now, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Skip(err)
	}
	for boot, want := range map[string]bool{strings.TrimSpace(string(now)): true, "of-another-start": false, "": false} {
		s, _ := service(t, &fake{answer: func(string, string) (any, error) {
			return fullpoint.List{Restored: &fullpoint.Restored{Point: id, Boot: boot}}, nil
		}})
		if l, err := s.fulls(context.Background()); err != nil || l.Restart != want {
			t.Errorf("boot %q: %+v, %v", boot, l, err)
		}
	}
}
