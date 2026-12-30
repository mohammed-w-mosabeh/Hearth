package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
)

const healthy = "../../internal/helper/fixd/testdata/sysroots/example-laptop-healthy"

func TestCapture(t *testing.T) {
	r, err := sysroot.Open(healthy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	out := filepath.Join(t.TempDir(), "sysroots")
	var stdout, stderr bytes.Buffer
	args := []string{"--root", healthy, "--out", out}
	if code := capture(context.Background(), args, fixd.Tree{Root: r}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	dir := filepath.Join(out, "example-examplebook-14-gen-1")
	if b, err := os.ReadFile(filepath.Join(dir, "sys/class/dmi/id/product_name")); err != nil || string(b) != "EX100\n" { // #nosec G304 -- test file
		t.Fatalf("%q %v", b, err)
	}
	if !strings.Contains(stdout.String(), "hearth/kernel.log") || strings.Contains(stdout.String(), "run as root") {
		t.Errorf("output: %s", stdout.String())
	}
	// Never over an earlier capture.
	if code := capture(context.Background(), args, fixd.Tree{Root: r}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "exists") {
		t.Errorf("exit %d: %s", code, stderr.String())
	}
}

func TestUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{{nil, 2}, {[]string{"apply"}, 2}, {[]string{"capture", "x"}, 2}, {[]string{"capture", "--sh"}, 2}, {[]string{"help"}, 0}, {[]string{"version"}, 0}} {
		var out, errs bytes.Buffer
		if got := run(context.Background(), tc.args, &out, &errs); got != tc.want {
			t.Errorf("%v: exit %d", tc.args, got)
		}
	}
}
