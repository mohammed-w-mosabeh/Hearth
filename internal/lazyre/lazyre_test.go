package lazyre

import (
	"sync"
	"testing"
)

func TestLazy(t *testing.T) {
	r := New(`^a(b+)$`)
	if r.re != nil {
		t.Fatal("compiled before its first use")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if m := r.FindStringSubmatch("abb"); len(m) != 2 || m[1] != "bb" {
				t.Error(m)
			}
		})
	}
	wg.Wait()
	if n, err := CompileAll(); err != nil || n != 1 {
		t.Error(n, err)
	}
	New(`(`)
	if _, err := CompileAll(); err == nil {
		t.Error("a wrong expression is not found")
	}
}
