package migrationphase

import (
	"context"
	"errors"
	"testing"
)

func TestSupervisorMigrationPhaseObservationPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, fixture := range []struct {
		name string
		ctx  context.Context
	}{{name: "nil context"}, {name: "canceled context", ctx: ctx}} {
		t.Run(fixture.name, func(t *testing.T) {
			resumePending, err := Pending(fixture.ctx, t.TempDir())
			if resumePending || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled journal observation invented a resume fact: pending=%t err=%v", resumePending, err)
			}
		})
	}
}
