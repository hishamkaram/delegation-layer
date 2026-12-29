package interrupt

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOnlyTerminalInterruptRequestsStop(t *testing.T) {
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGHUP, syscall.SIGTERM} {
		t.Run(s.String(), func(t *testing.T) {
			channel := make(chan os.Signal, 1)
			ctx, stop := observe(t.Context(), channel)
			defer stop()
			channel <- s
			select {
			case <-ctx.Done():
				if ctx.Err() != context.Canceled || Requested(ctx) != (s == os.Interrupt) || errors.Is(context.Cause(ctx), ErrTerminated) != (s != os.Interrupt) {
					t.Fatalf("signal %v cause %v", s, context.Cause(ctx))
				}
			case <-time.After(hanglimit.Duration):
				t.Fatal("notification did not reach service")
			}
		})
	}
}
