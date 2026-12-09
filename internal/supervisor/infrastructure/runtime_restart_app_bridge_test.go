package infrastructure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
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
		condition   infrastructure.PreparationCondition
		bits        infrastructure.PreparationCauses
		independent bool
	}{
		{"deadline", context.DeadlineExceeded, infrastructure.PreparationPending, infrastructure.PreparationCauseDeadline, false},
		{"canceled", context.Canceled, infrastructure.PreparationPending, infrastructure.PreparationCauseCanceled, false},
		{"inflight", pueue.ErrInFlight, infrastructure.PreparationPending, infrastructure.PreparationCauseInFlight, false},
		{"mixed binding", errors.Join(context.DeadlineExceeded, pueue.ErrBinding), infrastructure.PreparationTimeout, infrastructure.PreparationCauseDeadline | infrastructure.PreparationCauseBinding, false},
		{"retained cleanup", &retainedRuntimeWireError{error: context.DeadlineExceeded}, infrastructure.PreparationFault, infrastructure.PreparationCauseDeadline, true},
		{"wrong root", infrastructure.ErrIdentity, infrastructure.PreparationFault, infrastructure.PreparationCauseInfrastructureIdentity, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cause := &pueue.PrivateRuntimeRestartError{ReasonCode: "successor_not_ready", Err: errors.Join(pueue.ErrPrivateRuntimeRestartPending, fixture.cause)}
			outcome, err := infrastructure.RuntimeRestartWireForTest(t, cause, (infrastructurehost.Host{}).ClassifyPreparation)
			if err != nil || outcome.Validate() != nil {
				t.Fatalf("actual application/server wire failed: outcome=%+v err=%v", outcome, err)
			}
			if outcome.Condition != fixture.condition || outcome.Failure.Causes != infrastructure.PreparationCauseRuntimeRestartPending|fixture.bits || outcome.Failure.IndependentFault != fixture.independent {
				t.Fatalf("actual server condition lost typed pending or hid hard fault: got=%+v want=%s", outcome, fixture.condition)
			}
		})
	}
	bare, err := infrastructure.RuntimeRestartWireForTest(t, context.DeadlineExceeded, (infrastructurehost.Host{}).ClassifyPreparation)
	if err != nil || bare.Condition != infrastructure.PreparationTimeout || bare.Failure.Causes != infrastructure.PreparationCauseDeadline {
		t.Fatalf("runtime correction changed ordinary deadline classification: %+v err=%v", bare, err)
	}
}

// Issue #215: a pure custody refusal before acceptance crosses the actual
// server and strict wire as a typed refusal, not an opaque resident fault.
// A joined observation fault keeps the hard fault and its independent marker.
func TestRuntimeRestartCustodyRefusalCrossesActualWire(t *testing.T) {
	const reason = infrastructure.PreparationReasonRuntimeRestartCustodyUnavailable
	for _, fixture := range []struct {
		name        string
		cause       error
		condition   infrastructure.PreparationCondition
		independent bool
	}{
		{"pure refusal", infrastructure.ErrDaemonWaitCustody, infrastructure.PreparationRefused, false},
		{"joined observation fault", errors.Join(infrastructure.ErrDaemonWaitCustody, errors.New("private observation fault")), infrastructure.PreparationFault, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cause := &pueue.PrivateRuntimeRestartError{ReasonCode: string(reason), Err: fixture.cause}
			outcome, err := infrastructure.RuntimeRestartRefusalWireForTest(t, cause, (infrastructurehost.Host{}).ClassifyPreparation)
			if err != nil || outcome.Validate() != nil {
				t.Fatalf("actual application/server wire failed: outcome=%+v err=%v", outcome, err)
			}
			if outcome.RuntimeRestart != (infrastructure.RuntimeRestartReport{}) || outcome.Condition != fixture.condition || outcome.Failure.Causes != infrastructure.PreparationCauseDaemonWaitCustody || outcome.Failure.Reason != reason || outcome.Failure.IndependentFault != fixture.independent {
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
	if outcome.Condition != infrastructure.PreparationTimeout || outcome.Failure.Causes != infrastructure.PreparationCauseDeadline || outcome.Failure.IndependentFault {
		t.Fatalf("commit-guard deadline became a fault: %+v", outcome)
	}
	if !keeps {
		t.Fatal("matching resident closed on observation expiry")
	}
}
