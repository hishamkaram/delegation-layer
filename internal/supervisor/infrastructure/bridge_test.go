package infrastructure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
)

type retainedRuntimeWireError struct{ error }

func (e *retainedRuntimeWireError) Unwrap() error         { return e.error }
func (*retainedRuntimeWireError) RetainsResidentCleanup() {}

// The real application classifier feeds the actual server/failReply and strict
// Unix wire. No test chooses the returned condition or repeats its predicate.
func TestRuntimeRestartApplicationClassifierControlsActualWireCondition(t *testing.T) {
	for _, fixture := range []struct {
		name        string
		cause       error
		condition   infradisposition.PreparationCondition
		bits        infrapreparation.PreparationCauses
		independent bool
	}{
		{"deadline", context.DeadlineExceeded, infradisposition.PreparationPending, infrapreparation.PreparationCauseDeadline, false},
		{"canceled", context.Canceled, infradisposition.PreparationPending, infrapreparation.PreparationCauseCanceled, false},
		{"inflight", queueprotocol.ErrInFlight, infradisposition.PreparationPending, infrapreparation.PreparationCauseInFlight, false},
		{"mixed binding", errors.Join(context.DeadlineExceeded, queueprotocol.ErrBinding), infradisposition.PreparationTimeout, infrapreparation.PreparationCauseDeadline | infrapreparation.PreparationCauseBinding, false},
		{"retained cleanup", &retainedRuntimeWireError{error: context.DeadlineExceeded}, infradisposition.PreparationFault, infrapreparation.PreparationCauseDeadline, true},
		{"wrong root", infraorigin.ErrIdentity, infradisposition.PreparationFault, infrapreparation.PreparationCauseInfrastructureIdentity, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cause := &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_not_ready", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending, fixture.cause)}
			outcome, err := infrastructure.RuntimeRestartWireForTest(t, cause, (infrastructurehost.Host{}).ClassifyPreparation)
			if err != nil || outcome.Validate() != nil {
				t.Fatalf("actual application/server wire failed: outcome=%+v err=%v", outcome, err)
			}
			if outcome.Condition != fixture.condition || outcome.Failure.Causes != infrapreparation.PreparationCauseRuntimeRestartPending|fixture.bits || outcome.Failure.IndependentFault != fixture.independent {
				t.Fatalf("actual server condition lost typed pending or hid hard fault: got=%+v want=%s", outcome, fixture.condition)
			}
		})
	}
	bare, err := infrastructure.RuntimeRestartWireForTest(t, context.DeadlineExceeded, (infrastructurehost.Host{}).ClassifyPreparation)
	if err != nil || bare.Condition != infradisposition.PreparationTimeout || bare.Failure.Causes != infrapreparation.PreparationCauseDeadline {
		t.Fatalf("runtime correction changed ordinary deadline classification: %+v err=%v", bare, err)
	}
}

// Issue #215: a pure custody refusal before acceptance crosses the actual
// server and strict wire as a typed refusal, not an opaque resident fault.
// A joined observation fault keeps the hard fault and its independent marker.
func TestRuntimeRestartCustodyRefusalCrossesActualWire(t *testing.T) {
	const reason = infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable
	for _, fixture := range []struct {
		name        string
		cause       error
		condition   infradisposition.PreparationCondition
		independent bool
	}{
		{"pure refusal", waitcustody.ErrDaemonWaitCustody, infradisposition.PreparationRefused, false},
		{"joined observation fault", errors.Join(waitcustody.ErrDaemonWaitCustody, errors.New("private observation fault")), infradisposition.PreparationFault, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cause := &restartstate.PrivateRuntimeRestartError{ReasonCode: string(reason), Err: fixture.cause}
			outcome, err := infrastructure.RuntimeRestartRefusalWireForTest(t, cause, (infrastructurehost.Host{}).ClassifyPreparation)
			if err != nil || outcome.Validate() != nil {
				t.Fatalf("actual application/server wire failed: outcome=%+v err=%v", outcome, err)
			}
			if outcome.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) || outcome.Condition != fixture.condition || outcome.Failure.Causes != infrapreparation.PreparationCauseDaemonWaitCustody || outcome.Failure.Reason != reason || outcome.Failure.IndependentFault != fixture.independent {
				t.Fatalf("custody refusal lost its typed wire projection: got=%+v want=%s", outcome, fixture.condition)
			}
		})
	}
}

// Issue #221: a deadline inside the resident's commit-guard startup-intent read
// is observation expiry. Through the real application classifier it must stay a
// timeout without an evidence-fault cause, so the matching resident keeps
// same-From reconciliation instead of closing.
func TestRuntimeRestartCommitGuardDeadlineKeepsReconciliation(t *testing.T) {
	outcome, keeps, err := infrastructure.RuntimeRestartCommitGuardDeadlineForTest(t, (infrastructurehost.Host{}).ClassifyPreparation)
	if err != nil || outcome.Validate() != nil {
		t.Fatalf("actual application/server wire failed: outcome=%+v err=%v", outcome, err)
	}
	if outcome.Condition != infradisposition.PreparationTimeout || outcome.Failure.Causes != infrapreparation.PreparationCauseDeadline || outcome.Failure.IndependentFault {
		t.Fatalf("commit-guard deadline became a fault: %+v", outcome)
	}
	if !keeps {
		t.Fatal("matching resident closed on observation expiry")
	}
}
