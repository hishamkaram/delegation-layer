package restartview_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestRuntimeRestartObservationNeverCreatesState(t *testing.T) {
	missing := filepath.Join(testsupport.CanonicalTemp(t), "missing")
	from := restartstate.RuntimeRestartReference("v1:missing-reference")
	if pending, err := restartview.Pending(t.Context(), missing); err != nil || pending {
		t.Fatalf("absent runtime observation = %t, %v", pending, err)
	}
	if _, err := restartview.Observe(t.Context(), missing, from); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartReferenceNotRetained) {
		t.Fatalf("absent receipt observation = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := restartview.Pending(ctx, missing); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled observation ignored deadline: %v", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("observational command created root: %v", err)
	}
}
