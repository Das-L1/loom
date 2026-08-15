package net

import (
	"context"
	"time"

	"github.com/Das-L1/loom/internal/registry"
)

func contextWithTimeout(rc registry.RunCtx, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(rc.Ctx(), d)
}
