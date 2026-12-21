package continuecmd

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

func TestContinuationCallerIdentityValidatedBeforeOpeningState(t *testing.T) {
	result := ContinueContext(t.Context(), dispatchrequest.DispatchRequest{}, ContinuationOptions{SuccessorTaskID: "invalid"})
	if result.Phase != ContinueValidation || result.Failure == nil || result.Root != "" {
		t.Fatalf("invalid successor reached state resolution: %+v", result)
	}
	const requested = "0123456789abcdef0123456789abcdef"
	if id, err := continuationSuccessorID(requested); err != nil || id != requested {
		t.Fatalf("caller ID changed: %q, %v", id, err)
	}
	id, err := continuationSuccessorID("")
	if err != nil {
		t.Fatal(err)
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		t.Fatalf("default generator did not produce a valid ID: %v", err)
	}
}
