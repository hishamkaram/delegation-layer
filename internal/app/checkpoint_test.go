package app

import (
	"context"
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/guardianworkspace"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/checkpointcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/checkpointreplay"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func checkpointHarness() checkpointcase.Harness {
	return checkpointcase.Harness{
		Bind: bindWorkspaceRuntime,
		Complete: func(inputs workspacecase.Inputs, store *taskdir.Store, id string) error {
			return guardianworkspace.Reconcile(store, runnerargs.Values{WorkspaceOperation: true, TaskID: id}, guardianRuntime(workspaceFixtureDependencies(inputs)).Workspace)
		},
		Run: func(argv []string, stdout, stderr io.Writer, inputs *workspacecase.Inputs) int {
			var deps Dependencies
			if inputs != nil {
				deps = workspaceFixtureDependencies(*inputs)
			}
			return Run(argv, stdout, stderr, deps)
		},
		Admit: func(ctx context.Context, values commandinput.Values, in workspacecase.Inputs, opts workspacesubmission.OperationOptions) commandcapture.Result {
			r := runCheckpointCommandContext(ctx, Arguments{Values: values}, workspaceFixtureDependencies(in).storeDependencies(), opts)
			return commandcapture.Of(r.response, r.code, r.err)
		},
	}
}

func TestOrdinaryCheckpointCreatesAndRemovesThroughCoordinatorWorkerAndGuardianCompletion(t *testing.T) {
	checkpointcase.OrdinaryCheckpointCreatesAndRemovesThroughCoordinatorWorkerAndGuardianCompletion(t, checkpointHarness())
}

func TestCheckpointRemovalRaceSubmitsOnlyRegisteredWinnerAndRetriesAfterClosedFailure(t *testing.T) {
	checkpointcase.RemovalRaceSubmitsOnlyRegisteredWinnerAndRetriesAfterClosedFailure(t, checkpointHarness())
}

func TestCheckpointRemovalUsesOnlyCommonDirectoryAndRefusesItsLoss(t *testing.T) {
	checkpointcase.RemovalUsesOnlyCommonDirectoryAndRefusesItsLoss(t, checkpointHarness())
}

func TestManagedCheckpointAcknowledgesOnlyItsReservedRequestAndSettlesOnCompletion(t *testing.T) {
	checkpointcase.ManagedCheckpointAcknowledgesOnlyItsReservedRequestAndSettlesOnCompletion(t, checkpointHarness())
}

func TestManagedCheckpointResponseKeepsOwnerFaultJoinedWithPending(t *testing.T) {
	checkpointcase.ManagedCheckpointResponseKeepsOwnerFaultJoinedWithPending(t, checkpointHarness())
}

func TestManagedCheckpointResponsePendingOnly(t *testing.T) {
	checkpointcase.ManagedCheckpointResponsePendingOnly(t, checkpointHarness())
}

func TestCheckpointOrdinaryLifecycleThroughCommands(t *testing.T) {
	checkpointcase.OrdinaryLifecycleThroughCommands(t, checkpointHarness())
}

func TestCheckpointSelectedFailedRemovalKeepsItsOwnExit(t *testing.T) {
	checkpointcase.SelectedFailedRemovalKeepsItsOwnExit(t, checkpointHarness())
}

func TestCheckpointOperationSelectorAuthenticatesRemovalOnly(t *testing.T) {
	checkpointcase.OperationSelectorAuthenticatesRemovalOnly(t, checkpointHarness())
}

func TestCheckpointRemovalBeforeQualificationIsRefusedWithoutAttempt(t *testing.T) {
	checkpointcase.RemovalBeforeQualificationIsRefusedWithoutAttempt(t, checkpointHarness())
}

func TestCheckpointManagedCreationRefusesBusyUseOwner(t *testing.T) {
	checkpointcase.ManagedCreationRefusesBusyUseOwner(t, checkpointHarness())
}

func TestCheckpointCommandsRefuseMissingRootWithoutInitializing(t *testing.T) {
	checkpointcase.CommandsRefuseMissingRootWithoutInitializing(t, checkpointHarness())
}

func TestCheckpointListOfEmptyRootEmitsEmptyPage(t *testing.T) {
	checkpointcase.ListOfEmptyRootEmitsEmptyPage(t, checkpointHarness())
}

func TestCheckpointListReadsMetadataOnly(t *testing.T) {
	checkpointcase.ListReadsMetadataOnly(t, checkpointHarness())
}

func TestCheckpointStatusObservesUnavailableCreationSuccessfully(t *testing.T) {
	checkpointcase.StatusObservesUnavailableCreationSuccessfully(t, checkpointHarness())
}

func TestCheckpointStatusRedrivesInterruptedManagedAdmissionOnce(t *testing.T) {
	checkpointreplay.StatusRedrivesInterruptedManagedAdmissionOnce(t, checkpointHarness())
}

func TestCheckpointStatusReplaysMatchingQueueRowWithoutResubmission(t *testing.T) {
	checkpointreplay.StatusReplaysMatchingQueueRowWithoutResubmission(t, checkpointHarness())
}

func TestCheckpointStatusSettlesClosedManagedHelperOnce(t *testing.T) {
	checkpointreplay.StatusSettlesClosedManagedHelperOnce(t, checkpointHarness())
}

func TestCheckpointStatusLeavesAnotherCheckpointReservationAlone(t *testing.T) {
	checkpointreplay.StatusLeavesAnotherCheckpointReservationAlone(t, checkpointHarness())
}

func TestCheckpointStatusRefusesCorruptManagedReservation(t *testing.T) {
	checkpointreplay.StatusRefusesCorruptManagedReservation(t, checkpointHarness())
}

func TestCheckpointFixtureAbortRetainsRecordsUntilGuardianJoin(t *testing.T) {
	checkpointreplay.FixtureAbortRetainsRecordsUntilGuardianJoin(t, checkpointHarness())
}
