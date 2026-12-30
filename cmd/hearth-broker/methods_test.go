package main

import (
	"log/slog"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// TestOnlyReads: what an AI client can make hearthd ask (SECURITY S36) is
// there, and is no method that polkit guards, so none that changes something.
func TestOnlyReads(t *testing.T) {
	methods, err := allMethods(slog.New(slog.DiscardHandler), &broker.FileAudit{Path: t.TempDir() + "/audit"}, func() []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]broker.Method{}
	for _, m := range methods {
		have[m.Name] = m
	}
	for name := range broker.OnlyReads {
		if m, ok := have[name]; !ok || m.Privileged || m.Handle == nil {
			t.Errorf("%s: there %v, privileged %v", name, ok, m.Privileged)
		}
	}
}
