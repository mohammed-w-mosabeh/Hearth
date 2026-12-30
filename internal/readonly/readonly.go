// Package readonly marks work that may only read: what an AI client asks for
// (SECURITY S36). Where hearthd changes something, asks its broker or issues
// a preview token, the mark is checked and refused, so a reading route that
// one day did more would fail for such a client instead of doing it.
package readonly

import (
	"context"
	"errors"
)

type key struct{}

// With marks ctx: from here on only reading is allowed.
func With(ctx context.Context) context.Context { return context.WithValue(ctx, key{}, true) }

// Is reports whether ctx may only read.
func Is(ctx context.Context) bool { v, _ := ctx.Value(key{}).(bool); return v }

// Err is the refusal.
var Err = errors.New("this may only read")
