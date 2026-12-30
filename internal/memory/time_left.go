package memory

import (
	"context"
	"time"
)

// WithinHalfTheTimeLeft bounds a step that only sharpens an answer, so the
// step that gives the answer still has time to run when the first one is late.
func WithinHalfTheTimeLeft(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, isBounded := ctx.Deadline()
	if !isBounded {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Until(deadline)/2)
}
