package readonly

import (
	"context"
	"testing"
)

func TestMark(t *testing.T) {
	ctx, stop := context.WithCancel(With(context.Background()))
	defer stop()
	if Is(context.Background()) || !Is(ctx) || !Is(context.WithoutCancel(ctx)) {
		t.Fatal("mark")
	}
}
