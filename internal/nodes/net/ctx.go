package net

import (
	"context"
	"time"

	"github.com/ludwig/loom/internal/registry"
)

// contextWithTimeout bounds one operation without letting it outlive a
// cancelled run.
func contextWithTimeout(rc registry.RunCtx, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(rc.Ctx(), d)
}
