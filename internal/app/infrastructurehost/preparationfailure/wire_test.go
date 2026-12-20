package preparationfailure_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	taskdeferral "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestInfrastructurePreparationFailurePreservesExactDomainLeaves(t *testing.T) {
	for _, fixture := range []struct {
		err  error
		want infrapreparation.PreparationCauses
	}{
		{queueprotocol.ErrPrivateSupervisorMigrationRequired, infrapreparation.PreparationCausePrivateMigrationRequired},
		{pueue.ErrPrivateSupervisorMigrationBusy, infrapreparation.PreparationCausePrivateMigrationBusy},
		{pueue.ErrHistoricalTargetUnsupported, infrapreparation.PreparationCauseHistoricalTargetUnsupported},
		{grouprecord.ErrGroupMigrationRequired, infrapreparation.PreparationCauseInspectionMigrationRequired},
		{grouprecord.ErrGroupMigrationBusy, infrapreparation.PreparationCauseInspectionMigrationBusy},
		{grouprecord.ErrGroupMigrationUnsupported, infrapreparation.PreparationCauseInspectionMigrationUnsupported},
		{pueue.ErrPrivateSupervisorTransitionIncomplete, infrapreparation.PreparationCauseTransitionIncomplete},
		{pueue.ErrPrivateSupervisorNotInitialized, infrapreparation.PreparationCauseNotInitialized},
		{pueue.ErrPrivateEndpointRefused, infrapreparation.PreparationCauseEndpointRefused},
		{queueprotocol.ErrBinding, infrapreparation.PreparationCauseBinding},
		{queueprotocol.ErrConfiguration, infrapreparation.PreparationCauseConfiguration},
		{queueprotocol.ErrUnknown, infrapreparation.PreparationCauseUnknown},
		{queueprotocol.ErrInFlight, infrapreparation.PreparationCauseInFlight},
		{commandstatus.ErrStatusOperational, infrapreparation.PreparationCauseStatusOperational},
		{queueprotocol.ErrControlLimit, infrapreparation.PreparationCauseControlLimit},
		{task.ErrLockBusy, infrapreparation.PreparationCauseLockBusy},
		{context.DeadlineExceeded, infrapreparation.PreparationCauseDeadline},
		{context.Canceled, infrapreparation.PreparationCauseCanceled},
		{infraorigin.ErrIdentity, infrapreparation.PreparationCauseInfrastructureIdentity},
		{taskfault.ErrIdentityMismatch, infrapreparation.PreparationCauseTaskIdentity},
		{task.ErrEvidenceFault, infrapreparation.PreparationCauseEvidenceFault},
		{restartstate.ErrPrivateRuntimeRestartPending, infrapreparation.PreparationCauseRuntimeRestartPending},
		{supervisormaintenance.ErrRuntimeQuiescenceBusy, infrapreparation.PreparationCauseRuntimeQuiescenceBusy},
		{prooferr.ErrUncertainDurability, infrapreparation.PreparationCauseUncertainDurability},
	} {
		t.Run(fixture.err.Error(), func(t *testing.T) {
			failure := (infrastructurehost.Host{}).ClassifyPreparation(fixture.err)
			if failure.Causes != fixture.want || failure.IndependentFault {
				t.Fatalf("exact leaf classification changed: %+v", failure)
			}
			projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: failure})
			if !errors.Is(projected, fixture.err) || errors.Is(projected, infraprotocol.ErrOwnerRequest) {
				t.Fatalf("known domain leaf gained a generic fault: %v", projected)
			}
		})
	}
}

func TestRuntimeRestartPendingPreparationKeepsExactCauseAcrossWire(t *testing.T) {
	assertRuntimeRestartMarkerWire(t)
	for _, fixture := range []struct {
		name  string
		cause error
		bits  infrapreparation.PreparationCauses
	}{
		{"deadline", context.DeadlineExceeded, infrapreparation.PreparationCauseDeadline},
		{"canceled", context.Canceled, infrapreparation.PreparationCauseCanceled},
		{"inflight", queueprotocol.ErrInFlight, infrapreparation.PreparationCauseInFlight},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			original := &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_not_ready", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending, fixture.cause)}
			assertRuntimeRestartObservationWire(t, original, fixture.bits)
		})
	}
	assertRuntimeRestartObservationFaults(t)
}

func TestRuntimeRestartPreparationDiagnosticsPreserveCauseContract(t *testing.T) {
	for _, fixture := range []struct {
		reason      string
		cause       error
		bits        infrapreparation.PreparationCauses
		independent bool
	}{
		{"runtime_restart_pending", restartstate.ErrPrivateRuntimeRestartPending, infrapreparation.PreparationCauseRuntimeRestartPending, false},
		{"successor_owner_pending", restartstate.ErrPrivateRuntimeRestartPending, infrapreparation.PreparationCauseRuntimeRestartPending, false},
		{"historical_owner_pending", errors.Join(restartstate.ErrPrivateRuntimeRestartPending), infrapreparation.PreparationCauseRuntimeRestartPending, false},
		{"successor_retirement_limit", errors.New("private retirement refusal"), 0, true},
		{"successor_birth_unknown", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, queueprotocol.ErrUnknown), infrapreparation.PreparationCauseRuntimeRestartPending | infrapreparation.PreparationCauseUnknown, false},
		{"successor_not_ready", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, context.DeadlineExceeded), infrapreparation.PreparationCauseRuntimeRestartPending | infrapreparation.PreparationCauseDeadline, false},
		// The custody sentinel is a classified leaf (#215); its successor reason
		// still selects a hard failure rather than the pre-acceptance refusal.
		{"successor_wait_custody_unknown", waitcustody.ErrDaemonWaitCustody, infrapreparation.PreparationCauseDaemonWaitCustody, false},
		{"runtime_restart_custody_unavailable", waitcustody.ErrDaemonWaitCustody, infrapreparation.PreparationCauseDaemonWaitCustody, false},
		{"runtime_restart_custody_unavailable", errors.Join(waitcustody.ErrDaemonWaitCustody, errors.New("private observation fault")), infrapreparation.PreparationCauseDaemonWaitCustody, true},
	} {
		t.Run(fixture.reason, func(t *testing.T) {
			original := &restartstate.PrivateRuntimeRestartError{ReasonCode: fixture.reason, Err: fixture.cause}
			failure := (infrastructurehost.Host{}).ClassifyPreparation(original)
			want := infrapreparation.PreparationFailure{Causes: fixture.bits, Reason: infrapreparation.PreparationReason(fixture.reason), IndependentFault: fixture.independent}
			if failure != want {
				t.Fatalf("runtime diagnostic changed cause policy: got=%+v want=%+v", failure, want)
			}
			projected := preparationfailure.FailureError(roundTripRuntimeRestartFailure(t, failure))
			if supervisordiagnostic.FailureReason(projected) != fixture.reason || errors.Is(projected, infraprotocol.ErrOwnerRequest) != fixture.independent {
				t.Fatalf("runtime diagnostic changed across the consumer boundary: reason=%q cause=%v", supervisordiagnostic.FailureReason(projected), projected)
			}
			if errors.Is(projected, restartstate.ErrPrivateRuntimeRestartPending) != errors.Is(original, restartstate.ErrPrivateRuntimeRestartPending) {
				t.Fatalf("runtime diagnostic supplied or erased restart authority: %v", projected)
			}
		})
	}
}

func assertRuntimeRestartMarkerWire(t *testing.T) {
	t.Helper()
	failure := (infrastructurehost.Host{}).ClassifyPreparation(restartstate.ErrPrivateRuntimeRestartPending)
	if failure.Causes == 0 || failure.IndependentFault {
		t.Fatalf("runtime restart fence became an opaque setup fault: %+v", failure)
	}
	data, err := controlrecord.MarshalCanonical(failure)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrapreparation.PreparationFailure
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatal(err)
	}
	projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, Failure: decoded})
	if !errors.Is(projected, restartstate.ErrPrivateRuntimeRestartPending) || !errors.Is(projected, infraprotocol.ErrOwnerPending) || errors.Is(projected, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("runtime restart pending lost exact retry identity: %v", projected)
	}
	for _, cause := range []error{os.ErrPermission, &retainedfault.Error{Cause: restartstate.ErrPrivateRuntimeRestartPending}} {
		mixed := (infrastructurehost.Host{}).ClassifyPreparation(errors.Join(restartstate.ErrPrivateRuntimeRestartPending, cause))
		if mixed.Causes != failure.Causes || !mixed.IndependentFault {
			t.Fatalf("joined storage or cleanup failure became pure pending: %+v", mixed)
		}
		projected = preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: mixed})
		if !errors.Is(projected, restartstate.ErrPrivateRuntimeRestartPending) || !errors.Is(projected, infraprotocol.ErrOwnerRequest) {
			t.Fatalf("mixed pending lost its independent fault: %v", projected)
		}
	}
}

func assertRuntimeRestartObservationWire(t *testing.T, original error, observation infrapreparation.PreparationCauses) {
	t.Helper()
	failure := (infrastructurehost.Host{}).ClassifyPreparation(original)
	want := infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending | observation, Reason: infrapreparation.PreparationReasonSuccessorNotReady}
	if failure != want {
		t.Fatalf("typed known-born observation lost exact causes/reason or gained Binding/fault: got=%+v want=%+v", failure, want)
	}
	decoded := roundTripRuntimeRestartFailure(t, failure)
	// This isolates the app's classification/reconstruction bridge. The
	// server's actual timeout selection has its own component/native coverage.
	projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, Failure: decoded})
	if !errors.Is(projected, infraprotocol.ErrOwnerPending) || !errors.Is(projected, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(projected, queueprotocol.ErrBinding) || errors.Is(projected, infraprotocol.ErrOwnerRequest) || supervisordiagnostic.FailureReason(projected) != "successor_not_ready" {
		t.Fatalf("typed known-born observation became an independent setup fault: %v", projected)
	}
}

func assertRuntimeRestartObservationFaults(t *testing.T) {
	t.Helper()
	for _, fixture := range []struct {
		name        string
		extra       error
		bits        infrapreparation.PreparationCauses
		independent bool
	}{
		{"binding", queueprotocol.ErrBinding, infrapreparation.PreparationCauseBinding, false},
		{"permission", os.ErrPermission, 0, true},
		{"retained cleanup", &retainedfault.Error{Cause: restartstate.ErrPrivateRuntimeRestartPending}, 0, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			original := &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_not_ready", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending, context.DeadlineExceeded, fixture.extra)}
			failure := (infrastructurehost.Host{}).ClassifyPreparation(original)
			want := infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending | infrapreparation.PreparationCauseDeadline | fixture.bits, Reason: infrapreparation.PreparationReasonSuccessorNotReady, IndependentFault: fixture.independent}
			if failure != want {
				t.Fatalf("typed observation concealed a binding/cleanup fault: got=%+v want=%+v", failure, want)
			}
			projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: roundTripRuntimeRestartFailure(t, failure)})
			if errors.Is(projected, infraprotocol.ErrOwnerPending) || !errors.Is(projected, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(projected, infraprotocol.ErrOwnerRequest) != fixture.independent || errors.Is(projected, queueprotocol.ErrBinding) != (fixture.bits != 0) {
				t.Fatalf("mixed typed failure lost its fault identity: %v", projected)
			}
		})
	}
}

func roundTripRuntimeRestartFailure(t *testing.T, failure infrapreparation.PreparationFailure) infrapreparation.PreparationFailure {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(failure)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrapreparation.PreparationFailure
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != failure {
		t.Fatalf("typed runtime failure changed across strict wire: got=%+v want=%+v err=%v", decoded, failure, err)
	}
	return decoded
}

func TestInfrastructurePreparationFailurePreservesJoinedPolicies(t *testing.T) {
	for _, fixture := range []struct {
		name        string
		err         error
		want        infrapreparation.PreparationCauses
		independent bool
		deferable   bool
	}{
		{"required binding", errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, queueprotocol.ErrBinding), infrapreparation.PreparationCausePrivateMigrationRequired | infrapreparation.PreparationCauseBinding, false, false},
		{"unknown inflight", errors.Join(queueprotocol.ErrUnknown, queueprotocol.ErrInFlight), infrapreparation.PreparationCauseUnknown | infrapreparation.PreparationCauseInFlight, false, false},
		{"pure transition", pueue.ErrPrivateSupervisorTransitionIncomplete, infrapreparation.PreparationCauseTransitionIncomplete, false, true},
		{"transition required", errors.Join(pueue.ErrPrivateSupervisorTransitionIncomplete, queueprotocol.ErrPrivateSupervisorMigrationRequired), infrapreparation.PreparationCauseTransitionIncomplete | infrapreparation.PreparationCausePrivateMigrationRequired, false, false},
		{"transition IO", errors.Join(pueue.ErrPrivateSupervisorTransitionIncomplete, os.ErrPermission), infrapreparation.PreparationCauseTransitionIncomplete, true, false},
		{"transition retained", &retainedfault.Error{Cause: pueue.ErrPrivateSupervisorTransitionIncomplete}, infrapreparation.PreparationCauseTransitionIncomplete, true, false},
		{"busy retained", &retainedfault.Error{Cause: pueue.ErrPrivateSupervisorMigrationBusy}, infrapreparation.PreparationCausePrivateMigrationBusy, true, false},
		{"submission Is alias", pueue.ErrPrivateSupervisorSubmissionIncomplete, 0, true, false},
		{"opaque non-comparable", opaquePreparationFixtureError{"private fixture content"}, 0, true, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			failure := (infrastructurehost.Host{}).ClassifyPreparation(fixture.err)
			if failure.Causes != fixture.want || failure.IndependentFault != fixture.independent {
				t.Fatalf("whole error classification lost a cause: %+v", failure)
			}
			projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: failure})
			if taskdeferral.TaskMaintenanceCompletionRefused(projected) != fixture.deferable {
				t.Fatalf("routing changed canonical deferral policy: %v", projected)
			}
			if errors.Is(projected, infraprotocol.ErrOwnerRequest) != fixture.independent {
				t.Fatalf("routing lost or invented an independent fault: %v", projected)
			}
		})
	}
}

func TestInfrastructurePreparationFailureReasonCannotHideOpaqueFault(t *testing.T) {
	private := "/private/fixture/never-send-to-owner-wire"
	original := &recoveryfault.PrivateRecoveryError{ReasonCode: "state_unreadable", Err: errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, errors.New(private))}
	failure := (infrastructurehost.Host{}).ClassifyPreparation(original)
	if failure.Reason != infrapreparation.PreparationReasonStateUnreadable || failure.Causes != infrapreparation.PreparationCausePrivateMigrationRequired || !failure.IndependentFault {
		t.Fatalf("closed reason concealed IO fault: %+v", failure)
	}
	projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: failure})
	if supervisordiagnostic.FailureReason(projected) != "state_unreadable" || !errors.Is(projected, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(projected, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("reason or failure identities lost: %v", projected)
	}
	if strings.Contains(projected.Error(), private) {
		t.Fatal("projection exposed opaque host diagnostic")
	}
}

func TestInfrastructurePreparationHistoricalRefusalSurvivesWire(t *testing.T) {
	private := "/private/fixture/historical-close-fault"
	for _, opaque := range []bool{false, true} {
		t.Run(map[bool]string{false: "historical refusal", true: "joined opaque fault"}[opaque], func(t *testing.T) {
			cause := errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, pueue.ErrHistoricalTargetNotReady)
			if opaque {
				cause = errors.Join(cause, errors.New(private))
			}
			assertHistoricalPreparationWireRoundTrip(t, cause, private)
		})
	}
}

func assertHistoricalPreparationWireRoundTrip(t *testing.T, cause error, private string) {
	t.Helper()
	original := &recoveryfault.PrivateRecoveryError{ReasonCode: "historical_target_not_ready", Err: cause}
	failure := (infrastructurehost.Host{}).ClassifyPreparation(original)
	if failure.Causes != infrapreparation.PreparationCausePrivateMigrationRequired || failure.Reason != infrapreparation.PreparationReasonHistoricalTargetNotReady || !failure.IndependentFault {
		t.Fatalf("historical refusal lost its required cause, reason or unmapped fault: %+v", failure)
	}
	data, err := controlrecord.MarshalCanonical(failure)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrapreparation.PreparationFailure
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != failure {
		t.Fatalf("historical failure wire round trip: %+v: %v", decoded, err)
	}
	projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: decoded})
	if !errors.Is(projected, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(projected, infraprotocol.ErrOwnerRequest) || supervisordiagnostic.FailureReason(projected) != "historical_target_not_ready" {
		t.Fatalf("historical refusal lost required or independent fault: %v", projected)
	}
	if strings.Contains(string(data), private) || strings.Contains(projected.Error(), private) {
		t.Fatal("historical projection exposed an opaque host diagnostic")
	}
}

type opaquePreparationFixtureError []string

func (opaquePreparationFixtureError) Error() string { return "opaque fixture failure" }

func TestInspectionProofPendingUsesExistingBusyWireCause(t *testing.T) {
	pending := errors.Join(grouprecord.ErrGroupMigrationBusy, guardianclosure.ErrProofPending)
	failure := (infrastructurehost.Host{}).ClassifyPreparation(pending)
	if failure.Causes != infrapreparation.PreparationCauseInspectionMigrationBusy || failure.IndependentFault {
		t.Fatalf("proof pending gained a fault: %+v", failure)
	}
	data, err := controlrecord.MarshalCanonical(failure)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrapreparation.PreparationFailure
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatal(err)
	}
	projected := preparationfailure.FailureError(decoded)
	if !errors.Is(projected, grouprecord.ErrGroupMigrationBusy) || errors.Is(projected, infraprotocol.ErrOwnerRequest) || errors.Is(projected, guardianclosure.ErrProofPending) {
		t.Fatalf("busy wire identity lost or fabricated proof pending: %v", projected)
	}
	mixed := (infrastructurehost.Host{}).ClassifyPreparation(errors.Join(pending, os.ErrPermission))
	if !mixed.IndependentFault || mixed.Causes != failure.Causes {
		t.Fatalf("proof pending hid storage failure: %+v", mixed)
	}
}

func TestInspectionBusyWireDoesNotFabricateProofPending(t *testing.T) {
	failure := (infrastructurehost.Host{}).ClassifyPreparation(grouprecord.ErrGroupMigrationBusy)
	projected := preparationfailure.FailureError(failure)
	if !errors.Is(projected, grouprecord.ErrGroupMigrationBusy) || errors.Is(projected, guardianclosure.ErrProofPending) {
		t.Fatalf("wire manufactured guardian observation: %v", projected)
	}
}
