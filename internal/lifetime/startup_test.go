//go:build linux || darwin

package lifetime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/startup"
)

func TestIndependentStartupFixture(t *testing.T) { startup.Run(t) }
func TestIndependentStartupNativeProof(t *testing.T) {
	startup.Prove(t, lifetime.ObserveFixturePlacement)
}

func TestNestedNativeObservationPreservesCallerContext(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired=%t", expired), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			want := context.Canceled
			if expired {
				ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
				defer cancel()
				want = context.DeadlineExceeded
			}
			observed, err := lifetime.ObserveFixturePlacement(ctx, os.Getpid(), "")
			if !errors.Is(err, want) || observed.Present {
				t.Fatalf("native observation discarded caller context: present=%t err=%v want=%v", observed.Present, err, want)
			}
		})
	}
}
