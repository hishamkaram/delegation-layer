package stoprecord

import (
	"context"
	"errors"
	"os"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestOwnerStopSnapshotReadErrorKeepsConcreteFaults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cause    error
		identity bool
	}{
		{"canceled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
		{"evidence cancellation", errors.Join(task.ErrEvidenceFault, context.Canceled), false},
		{"identity cancellation", errors.Join(infraorigin.ErrIdentity, context.Canceled), true},
		{"permission cancellation", errors.Join(os.ErrPermission, context.Canceled), true},
		{"permission", os.ErrPermission, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ownerStopSnapshotReadError(tc.cause)
			if errors.Is(got, infraorigin.ErrIdentity) != tc.identity || !errors.Is(got, tc.cause) {
				t.Fatalf("snapshot read classification lost concrete cause: %v", got)
			}
		})
	}
}
