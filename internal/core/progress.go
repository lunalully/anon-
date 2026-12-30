package core

import (
	"context"

	"github.com/lunalully/anon-/pkg/models"
)

type progressKey struct{}

// WithProgress attaches a progress callback to ctx so collection modules can
// report per-source activity without changing the Collector interface.
func WithProgress(ctx context.Context, fn func(models.ProgressEvent)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, fn)
}

// EmitProgress forwards an event to the callback attached to ctx, if any.
// It is safe to call from multiple goroutines.
func EmitProgress(ctx context.Context, ev models.ProgressEvent) {
	if fn, ok := ctx.Value(progressKey{}).(func(models.ProgressEvent)); ok && fn != nil {
		fn(ev)
	}
}
