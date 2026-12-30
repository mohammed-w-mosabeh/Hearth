package polkit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckNeedsAKnownProcess(t *testing.T) {
	// No connection is given: an unknown caller must be refused before
	// anything is asked.
	for _, p := range []Process{{}, {PID: 7}, {PID: -1, Start: 5}, {Start: 5}} {
		if ok, err := Check(t.Context(), nil, p, "org.hearth.test", nil); ok || err == nil {
			t.Errorf("%+v: %v %v", p, ok, err)
		}
	}
}

func TestStartTime(t *testing.T) {
	const rest = " S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 4242 20 21"
	for name, c := range map[string]struct {
		stat string
		want uint64
	}{
		"plain":            {"7 (cat)" + rest, 4242},
		"name with braces": {"7 (a) S 1 (b) c)" + rest, 4242},
		"short":            {"7 (cat) S 1 2", 0},
		"no name":          {"7 cat", 0},
		"empty":            {"", 0},
	} {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "7"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "7", "stat"), []byte(c.stat), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := StartTime(root, 7); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	if StartTime(t.TempDir(), 7) != 0 {
		t.Error("a process that is gone has a start time")
	}
}
