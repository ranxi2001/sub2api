package mihomo

import (
	"context"
	"time"
)

func waitReloadLock(ctx context.Context, attempt func() bool) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
