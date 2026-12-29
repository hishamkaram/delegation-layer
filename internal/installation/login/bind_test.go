package login

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestBoundLoginDistinguishesSessionLossFromCallerShutdown(t *testing.T) {
	failure := errors.New("logind probe failed")
	for _, test := range []struct {
		name       string
		stop       bool
		monitorErr error
	}{
		{name: "logout"},
		{name: "verification failure", monitorErr: failure},
		{name: "command cancelled", stop: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer stop()
			observe := func(watch context.Context) error {
				if test.stop {
					<-watch.Done()
				}
				return test.monitorErr
			}
			var lost bool
			err := bound(ctx, "seat", observe, func(session context.Context) error {
				if test.stop {
					stop()
				}
				<-session.Done()
				lost = SessionLost(session)
				return nil
			})
			if lost == test.stop || !errors.Is(err, test.monitorErr) {
				t.Fatalf("lost=%t, monitor error=%v", lost, err)
			}
		})
	}
}
