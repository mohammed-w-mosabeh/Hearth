package main

import (
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// A mistake in a pattern would otherwise show only when it is first used.
func TestPatternsCompile(t *testing.T) {
	if _, err := lazyre.CompileAll(); err != nil {
		t.Fatal(err)
	}
}
