//go:build realapps

package homepage

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRealApp reads one card from an app that test/cards/run.sh started.
func TestRealApp(t *testing.T) {
	b, err := os.ReadFile(os.Getenv("HEARTH_CARD")) //nolint:gosec // written by run.sh
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		App    string            `json:"app"`
		URL    string            `json:"url"`
		Inputs map[string]string `json:"inputs"`
		Keys   map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	card := &Card{App: v.App, Inputs: v.Inputs}
	app, err := card.app()
	if err != nil {
		t.Fatal(err)
	}
	p := newProber(NewDialer(0), nil)
	read := func(keys map[string]string) ([]CardValue, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		run, _, err := newCardRun(p, app, card, v.URL, "", keys)
		if err != nil {
			return nil, err
		}
		return run.read(ctx)
	}
	got, err := read(v.Keys)
	if err != nil {
		t.Fatalf("%s: %v", v.App, err)
	}
	var out []string
	for i, f := range app.Fields {
		n, _ := json.Marshal(got[i].N)
		if got[i].None {
			n = []byte("none")
			t.Errorf("%s: %s has no value", v.App, f.Label)
		}
		out = append(out, f.Label+"="+string(n))
	}
	t.Logf("real %s: %s", v.App, strings.Join(out, " "))
	if len(v.Keys) > 0 {
		wrong := map[string]string{}
		for k, x := range v.Keys {
			wrong[k] = strings.Repeat("x", len(x))
		}
		if _, err := read(wrong); err == nil {
			t.Errorf("%s: a wrong key gave numbers", v.App)
		} else if r, code := reasonOf(err); r != cardRefused {
			t.Errorf("%s: a wrong key reads as %s %d", v.App, r, code)
		}
	}
}
