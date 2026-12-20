package connection

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func TestOperationErrorKeepsAcceptanceUnknownIdentity(t *testing.T) {
	err := &OperationError{Code: "acceptance_unknown", Message: "original request may have been accepted"}
	if !errors.Is(fmt.Errorf("observing: %w", err), protocol.ErrAcceptanceUnknown) {
		t.Fatal("operation envelope lost uncertainty marker")
	}
	if errors.Is(&OperationError{Code: "request_conflict"}, protocol.ErrAcceptanceUnknown) {
		t.Fatal("definite conflict misclassified unknown")
	}
}
