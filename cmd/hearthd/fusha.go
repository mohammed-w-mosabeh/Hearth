package main

import (
	"context"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/changes"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha"
)

// fushaEvents sums the timeline's package and container changes by day, for
// Fusha's growth chart.
func fushaEvents(ctx context.Context, t *changes.Tracker, from, to time.Time) []fusha.Event {
	const most = 40
	out := []fusha.Event{}
	events, _, err := t.Timeline(ctx, from, to, []string{changes.SourcePackages, changes.SourceContainers}, 5000)
	if err != nil {
		return out
	}
	at := map[string]int{}
	for _, e := range events {
		key := e.Time.Format(time.DateOnly) + e.Source
		i, ok := at[key]
		if !ok {
			if len(out) == most {
				break
			}
			i = len(out)
			at[key] = i
			out = append(out, fusha.Event{At: e.Time.UTC().Format(time.RFC3339), Source: e.Source, Title: e.Subject})
		}
		out[i].N++
	}
	return out
}
