package stoprecord

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Only absence and context causes on the optional record are an interrupted
// read; any concrete cause, and any read whose context has not ended, is left
// to the caller's fault classification.
func TestInterruptedOptionalReadOnlyAbsenceAndInterruption(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, cause := range []error{context.Canceled, errors.Join(os.ErrNotExist, context.Canceled)} {
		if got := interruptedOptionalRead(ended, cause); !errors.Is(got, context.Canceled) {
			t.Fatalf("interrupted optional read %v became %v", cause, got)
		}
	}
	for _, cause := range []error{nil, os.ErrPermission, errors.Join(os.ErrPermission, context.Canceled), errors.Join(task.ErrEvidenceFault, context.Canceled)} {
		if got := interruptedOptionalRead(ended, cause); got != nil {
			t.Fatalf("optional read %v was hidden as interruption %v", cause, got)
		}
	}
	if got := interruptedOptionalRead(t.Context(), errors.Join(os.ErrNotExist, context.Canceled)); got != nil {
		t.Fatalf("live context reported interruption %v", got)
	}
}
