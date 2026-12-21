package continuationfailure

import (
	"context"
	"errors"
	"io/fs"
	"testing"
)

func TestContinuationFailurePreservesCauseGraphAndSpecificStep(t *testing.T) {
	privateCause := &fs.PathError{Op: "open", Path: "/private/session-token", Err: fs.ErrPermission}
	closeFault := errors.New("private cleanup fault")
	original := errors.Join(privateCause, closeFault)
	specific := WithReason(PredecessorSessionHandoffFailed, original)
	wrapped := WithReason(PredecessorReconciliationFailed, errors.Join(specific, context.Canceled))
	var pathCause *fs.PathError
	if ReasonOf(wrapped) != "predecessor_session_handoff_failed" ||
		!errors.Is(wrapped, privateCause) || !errors.Is(wrapped, closeFault) || !errors.Is(wrapped, context.Canceled) ||
		!errors.As(wrapped, &pathCause) || pathCause.Path != privateCause.Path {
		t.Fatalf("diagnostic changed source step or cause graph: %v", wrapped)
	}
	if specific.Error() != original.Error() || WithReason(ValidationFailed, nil) != nil || ReasonOf(closeFault) != "" {
		t.Fatal("diagnostic changed error detail, success, or unclassified errors")
	}
}
