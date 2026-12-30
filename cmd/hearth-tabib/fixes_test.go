package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
)

type units struct{ started []string }

func (u *units) Start(_ context.Context, unit string) error {
	u.started = append(u.started, unit)
	return nil
}
func (*units) Settle(context.Context) error { return nil }

func (*units) Candidate(context.Context, string) (string, error) { return "", nil }
func (*units) Simulate(context.Context, string, ...string) (install, remove []string, err error) {
	return nil, nil, nil
}

func TestStatusAndReverts(t *testing.T) {
	root, state, log := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "audit.log")
	sys := &units{}
	recipe := `{"id":"fix-one","version":1,"title":"One\u009b","symptom":{"probe":"touchpad","finding":"x"},"risk":"system","takes":"reboot",
		"steps":[{"modprobe_option":{"module":"psmouse","options":"a=1"}}],"verify_probe":"touchpad","sources":["x"]}`
	e := &fix.Engine{Root: root, State: state, Sys: sys, Shipped: fstest.MapFS{"fix-one.json": {Data: []byte(recipe)}}}
	do := func(want int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if got := fixes(t.Context(), e, &audit.Writer{Path: log, NoSync: true}, args, &out, &errs); got != want {
			t.Fatalf("%v: exit %d, want %d: %s%s", args, got, want, out.String(), errs.String())
		}
		return out.String() + errs.String()
	}
	apply := func() {
		t.Helper()
		dry, err := e.DryRun(t.Context(), "fix-one")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Apply(t.Context(), "fix-one", dry.Plan); err != nil {
			t.Fatal(err)
		}
	}
	if got := do(0, "status"); got != "No fixes.\n" {
		t.Error(got)
	}
	do(0, "revert-all")
	apply()
	if got := do(0, "status"); !strings.Contains(got, "applied") || !strings.Contains(got, "One?") {
		t.Error(got)
	}
	if got := do(0, "revert", "1"); !strings.Contains(got, "reverted") || !strings.Contains(got, "Restart the machine") {
		t.Error(got)
	}
	do(1, "revert", "1")
	do(1, "revert", "9")
	do(2, "revert", "x")
	do(2, "revert")
	do(2, "status", "x")
	apply()
	if got := do(0, "revert-all"); !strings.Contains(got, "   2  reverted") {
		t.Error(got)
	}
	if left, _ := filepath.Glob(filepath.Join(root, "etc", "*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	b, err := os.ReadFile(log) // #nosec G304 -- test file
	if err != nil || strings.Count(string(b), "\n") != 5 || !strings.Contains(string(b), `"cmd":"RevertAll"`) || !strings.Contains(string(b), `"error_code":"bad_args"`) {
		t.Errorf("%v %s", err, b)
	}
}
