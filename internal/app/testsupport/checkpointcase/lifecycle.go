package checkpointcase

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspacecheckpoint "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint"
	checkpointremoval "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/removal"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
)

func OrdinaryCheckpointCreatesAndRemovesThroughCoordinatorWorkerAndGuardianCompletion(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	main := fixture.Lineage.Main
	lineagefixture.Write(t, filepath.Join(main, "tracked.txt"), "checkpoint edit\n")
	head := fixture.Lineage.GitIn(t, main, "rev-parse", "HEAD")
	checkpointID := fixture.beginOrdinary(t, main)
	fixture.RequireAdds(t, 1)
	fixture.RunHelper(t, checkpointID, true)
	created := fixture.observe(t, checkpointID)
	if created.State != checkpointcontract.CheckpointCheckpointed || !created.Usable || created.Selection != workspace.CheckpointOrdinary || created.Cwd != main {
		t.Fatalf("created checkpoint = %+v", created)
	}
	fixture.RequireCheckpointRef(t, created)
	if got := fixture.Lineage.GitIn(t, main, "show", created.CommitOID+":tracked.txt"); got != "checkpoint edit" {
		t.Fatalf("checkpoint content = %q", got)
	}
	if got := fixture.Lineage.GitIn(t, main, "rev-parse", "HEAD"); got != head {
		t.Fatalf("checkpoint moved HEAD to %s", got)
	}
	page, cursor, err := checkpointdescription.ListCheckpoints(fixture.Context(), fixture.Lineage.Store, "", 10)
	if err != nil || cursor != "" || len(page) != 1 || page[0].ID != checkpointID || !page[0].Usable {
		t.Fatalf("listed checkpoints = %+v, %q, %v", page, cursor, err)
	}
	removal, err := fixture.beginRemoval(t, checkpointID)
	removalID := RequireAcceptedPending(t, "removal", removal, err)
	fixture.RequireAdds(t, 2)
	fixture.RunHelper(t, removalID, true)
	fixture.requireRemoved(t, checkpointID, removalID, 1)
	again, err := fixture.beginRemoval(t, checkpointID)
	if err != nil || again.OperationID() != removalID || len(fixture.attempts(t, checkpointID)) != 1 {
		t.Fatalf("repeated removal = %+v, %v", again, err)
	}
	fixture.RequireAdds(t, 2)
}

func RemovalRaceSubmitsOnlyRegisteredWinnerAndRetriesAfterClosedFailure(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	checkpointID := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, checkpointID, true)
	var winner workspaceacknowledgement.ActionAcknowledgement
	var winnerErr error
	// The first caller observes head 0, then the second registers and submits
	// its own attempt while the first is still preparing its request.
	fixture.Hooks.Prepare = func() {
		fixture.Hooks.Prepare = nil
		winner, winnerErr = fixture.beginRemoval(t, checkpointID)
	}
	loser, err := fixture.beginRemoval(t, checkpointID)
	winnerID := RequireAcceptedPending(t, "winning removal", winner, winnerErr)
	// The loser redrives the winner's registered request. Its receipt names
	// task 9, which this fixture's empty supervisor status cannot observe, so
	// the whole error is a concrete observation fault, not accepted-pending.
	if !loser.Authorized() || loser.OperationID() != winnerID || !errors.Is(err, workspace.ErrPending) ||
		!errors.Is(err, queueprotocol.ErrUnknown) || workspacepending.PendingError(err) {
		t.Fatalf("losing caller = %+v, %v; want the winner's pending attempt %+v", loser, err, winner)
	}
	causeassert.Reject(t, "losing caller", err, workspace.ErrBusy)
	attempts := fixture.attempts(t, checkpointID)
	if len(attempts) != 1 || attempts[0].OperationID != winnerID {
		t.Fatalf("attempts after race = %+v", attempts)
	}
	fixture.RequireAdds(t, 2)
	fixture.requireUnregisteredRemovalNeverSubmitted(t, checkpointID, winnerID)

	fixture.RunHelper(t, winnerID, false)
	if failed := fixture.observe(t, checkpointID); failed.Removal == nil || failed.Removal.State != checkpointcontract.CheckpointUnavailable ||
		failed.Removal.ReasonCode != checkpointcontract.CheckpointRemovalResultUnavailable || failed.Usable {
		t.Fatalf("closed failed attempt = %+v", failed)
	}
	retry, err := fixture.beginRemoval(t, checkpointID)
	retryID := RequireAcceptedPending(t, "retry after closed failure", retry, err)
	if retryID == winnerID {
		t.Fatalf("retry reused the closed failed attempt %s", winnerID)
	}
	fixture.RequireAdds(t, 3)
	fixture.RunHelper(t, retryID, true)
	fixture.requireRemoved(t, checkpointID, retryID, 2)
	fixture.requireExactRemoval(t, checkpointID, checkpointdescription.CheckpointRemovalDescription{OperationID: winnerID, Attempts: 2, State: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointcontract.CheckpointRemovalResultUnavailable})
	fixture.requireExactRemoval(t, checkpointID, checkpointdescription.CheckpointRemovalDescription{OperationID: retryID, Attempts: 2, State: checkpointcontract.CheckpointRemoved})
}

// requireExactRemoval observes want's own attempt by its acknowledged ID
// beside the latest removal; both count the same registered attempts.
func (f Fixture) requireExactRemoval(t *testing.T, checkpointID string, want checkpointdescription.CheckpointRemovalDescription) {
	t.Helper()
	current, selected, err := checkpointremoval.ObserveCheckpointRemoval(f.Context(), f.Lineage.Store, f.Options, checkpointID, want.OperationID)
	if err != nil || selected == nil || *selected != want || current.Removal == nil || current.Removal.Attempts != want.Attempts || current.Removal.State != checkpointcontract.CheckpointRemoved {
		t.Fatalf("exact removal %s = %+v, current %+v, %v; want %+v", want.OperationID, selected, current.Removal, err, want)
	}
}

func (f Fixture) requireUnregisteredRemovalNeverSubmitted(t *testing.T, checkpointID, winnerID string) {
	t.Helper()
	ids, err := f.Lineage.Store.WorkspaceOperationIDs(f.Context())
	if err != nil {
		t.Fatal(err)
	}
	orphans := 0
	for _, id := range ids {
		if id == checkpointID || id == winnerID {
			continue
		}
		orphans++
		operation, loadErr := workspaceoperation.LoadOperation(f.Context(), f.Lineage.Store, id)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		_, receiptErr := operation.Receipt(f.Context())
		actionErr := workspacebinding.ValidateCheckpointAction(f.Context(), f.Lineage.Store, operation)
		if closeErr := operation.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		causeassert.Require(t, id, actionErr, taskfault.ErrIdentityMismatch)
		if !task.RecordAbsent(receiptErr) {
			t.Fatalf("losing request %s: receipt=%v action=%v", id, receiptErr, actionErr)
		}
	}
	if orphans != 1 {
		t.Fatalf("losing requests = %d, want 1", orphans)
	}
}

func RemovalUsesOnlyCommonDirectoryAndRefusesItsLoss(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	linked := fixture.Lineage.LinkedSource(t, filepath.Join(fixture.Lineage.Root, "linked"))
	transient := fixture.beginOrdinary(t, linked)
	fixture.RunHelper(t, transient, true)
	fixture.Lineage.GitIn(t, fixture.Lineage.Main, "worktree", "remove", "--force", linked)
	removal, err := fixture.beginRemoval(t, transient)
	removalID := RequireAcceptedPending(t, "removal without its source checkout", removal, err)
	fixture.RunHelper(t, removalID, true)
	fixture.requireRemoved(t, transient, removalID, 1)

	retained := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, retained, true)
	created := fixture.observe(t, retained)
	commonDir, moved := filepath.Join(fixture.Lineage.Main, ".git"), filepath.Join(fixture.Lineage.Root, "moved-git")
	if err = os.Rename(commonDir, moved); err != nil {
		t.Fatal(err)
	}
	refused, err := fixture.beginRemoval(t, retained)
	fixture.RunHelper(t, RequireAcceptedPending(t, "removal with a missing common directory", refused, err), true)
	if err = os.Rename(moved, commonDir); err != nil {
		t.Fatal(err)
	}
	described := fixture.observe(t, retained)
	if described.Removal == nil || described.Removal.State != checkpointcontract.CheckpointUnavailable || described.Removal.ReasonCode != checkpointcontract.CheckpointRemovalFailed || described.SnapshotRef == "" {
		t.Fatalf("missing common directory removal = %+v", described)
	}
	fixture.RequireCheckpointRef(t, created)
}

func ManagedCheckpointAcknowledgesOnlyItsReservedRequestAndSettlesOnCompletion(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	store := fixture.Lineage.Store
	resource, _ := fixture.Lineage.ProvisionedChild(t, fixture.Lineage.Main)
	foreign := lineagefixture.Subject("foreign use")
	fixture.Hooks.Prepare = func() {
		fixture.Hooks.Prepare = nil
		if _, err := resource.Reserve(fixture.Context(), foreign); err != nil {
			t.Error(err)
		}
	}
	refused, err := workspacecheckpoint.BeginManagedCheckpoint(fixture.Context(), store, resource, fixture.Options, time.Minute)
	causeassert.Require(t, "checkpoint of a reserved workspace", err, workspace.ErrBusy)
	if refused.Authorized() {
		t.Fatalf("checkpoint of a reserved workspace = %+v, %v; want unauthorized busy", refused, err)
	}
	if ids, idsErr := resource.OperationIDs(fixture.Context()); idsErr != nil || slices.Contains(ids, refused.OperationID()) {
		t.Fatalf("failed Reserve left a resource reference: %v, %v", ids, idsErr)
	}
	fixture.RequireAdds(t, 0)
	reservation, err := resource.Reservation(fixture.Context())
	if err != nil || reservation.Subject != foreign {
		t.Fatalf("busy refusal changed the reservation: %+v, %v", reservation, err)
	}
	if err = resource.CloseReservation(fixture.Context(), reservation, "operation-completed", ""); err != nil {
		t.Fatal(err)
	}

	accepted, err := workspacecheckpoint.BeginManagedCheckpoint(fixture.Context(), store, resource, fixture.Options, time.Minute)
	checkpointID := RequireAcceptedPending(t, "managed checkpoint", accepted, err)
	fixture.RequireAdds(t, 1)
	fixture.RunHelper(t, checkpointID, true)
	if _, err = resource.Reservation(fixture.Context()); !task.RecordAbsent(err) {
		t.Fatalf("completed checkpoint kept the workspace reserved: %v", err)
	}
	described := fixture.observe(t, checkpointID)
	if described.State != checkpointcontract.CheckpointCheckpointed || described.WorkspaceID != resource.Request().WorkspaceID || !described.Usable {
		t.Fatalf("managed checkpoint = %+v", described)
	}
	fixture.RequireCheckpointRef(t, described)
}

// acceptManagedCheckpoint accepts a managed checkpoint of a provisioned
// child whose helper has not published lifetime intent.
func acceptManagedCheckpoint(t *testing.T, fixture Fixture) (*workspaceresource.Resource, string) {
	t.Helper()
	resource, _ := fixture.Lineage.ProvisionedChild(t, fixture.Lineage.Main)
	accepted, err := workspacecheckpoint.BeginManagedCheckpoint(fixture.Context(), fixture.Lineage.Store, resource, fixture.Options, time.Minute)
	return resource, RequireAcceptedPending(t, "managed checkpoint", accepted, err)
}

// TestManagedCheckpointResponseKeepsOwnerFaultJoinedWithPending describes an
// accepted managed checkpoint whose helper has not published lifetime intent.
func ManagedCheckpointResponseKeepsOwnerFaultJoinedWithPending(t *testing.T, harness Harness) {
	fixture, child := harness.OwnerRelease(t)
	if !child {
		return
	}
	store := fixture.Lineage.Store
	resource, checkpointID := acceptManagedCheckpoint(t, fixture)
	fault := operationrelease.Inject(t, store, checkpointID)
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.Response(fixture.Context(), store, resource, checkpointID, controlresponse.New("workspace"), workspace.ErrPending))
	})
	operationrelease.RequireResponse(t, result, checkpointID, fault)
}

func ManagedCheckpointResponsePendingOnly(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	resource, checkpointID := acceptManagedCheckpoint(t, fixture)
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.Response(fixture.Context(), fixture.Lineage.Store, resource, checkpointID, controlresponse.New("workspace"), workspace.ErrPending))
	})
	operationrelease.RequireResponse(t, result, checkpointID, nil)
}
