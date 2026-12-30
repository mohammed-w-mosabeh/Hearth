package main

import (
	"strings"
	"testing"
)

func TestParseCommits(t *testing.T) {
	h := strings.Repeat("a", 40)
	got := parseCommits(h + "\t1700000000\tsaving\ta tab\nshort\t1\tx\n" + h + "\tnever\tx\n\n" + h)
	if len(got) != 1 || got[0].Hash != h[:12] || got[0].Time != 1700000000000 || got[0].Subject != "saving\ta tab" {
		t.Errorf("%+v", got)
	}
}
