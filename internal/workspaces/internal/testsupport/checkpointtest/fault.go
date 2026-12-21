package checkpointtest

import (
	"errors"
	"testing"

	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

// RequireConcreteFault distinguishes a concrete checkpoint fault from pending work.
func RequireConcreteFault(t *testing.T, consumer string, err error, cause error) {
	t.Helper()
	if !errors.Is(err, cause) || wspending.PendingError(err) {
		t.Fatalf("%s = %v; want concrete %v, not pending", consumer, err, cause)
	}
}
