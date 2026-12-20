package restartfailure_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartfailure"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type runtimeReadinessRetainedError struct{ cause error }

func (e *runtimeReadinessRetainedError) Error() string         { return e.cause.Error() }
func (e *runtimeReadinessRetainedError) Unwrap() error         { return e.cause }
func (*runtimeReadinessRetainedError) RetainsResidentCleanup() {}

func TestRuntimeRestartReadinessPreservesIndependentFaults(t *testing.T) {
	guardFault := errors.New("fixture generation guard revoked")
	for _, fault := range []struct {
		name  string
		cause error
	}{
		{"binding", protocol.ErrBinding},
		{"configuration", protocol.ErrConfiguration},
		{"schema", taskfault.ErrUnsupportedSchema},
		{"storage", os.ErrPermission},
		{"guard", guardFault},
		{"Is alias", runtimeReadinessDeadlineAliasError{}},
		{"non-comparable", runtimeReadinessOpaqueError("fixture")},
		{"retained cleanup", &runtimeReadinessRetainedError{cause: context.DeadlineExceeded}},
	} {
		t.Run(fault.name, func(t *testing.T) {
			original := errors.Join(context.DeadlineExceeded, fault.cause)
			observed := restartfailure.Readiness(original)
			if errors.Is(observed, restartstate.ErrPrivateRuntimeRestartPending) || !errors.Is(observed, context.DeadlineExceeded) || !errors.Is(observed, original) {
				t.Fatalf("observation deadline masked independent %s: %v", fault.name, observed)
			}
		})
	}
	original := errors.Join(context.DeadlineExceeded, protocol.ErrInFlight)
	observed := restartfailure.Readiness(original)
	if !errors.Is(observed, restartstate.ErrPrivateRuntimeRestartPending) || !errors.Is(observed, protocol.ErrInFlight) || !errors.Is(observed, context.DeadlineExceeded) {
		t.Fatalf("finite pending-command observation lost its causes: %v", observed)
	}
}

type runtimeReadinessDeadlineAliasError struct{}

func (runtimeReadinessDeadlineAliasError) Error() string { return "fixture Is alias" }
func (runtimeReadinessDeadlineAliasError) Is(target error) bool {
	return errors.Is(target, context.DeadlineExceeded)
}

type runtimeReadinessOpaqueError []byte

func (runtimeReadinessOpaqueError) Error() string { return "opaque fixture fault" }
