package groupmigration

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/selection"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrepareAlternatives writes the earlier candidate before the selected one
// so recovery must follow the selected identity, not the first proposal.
func PrepareAlternatives(ctx context.Context, store *taskdir.Store, legacy, selected grouprecord.GroupRequestRecord) error {
	firstProposal := selected
	firstProposal.Supervisor.DaemonExecutable += "-earlier"
	if err := inspectiongroup.PrepareGroupMigration(ctx, store, legacy, firstProposal); err != nil {
		return err
	}
	return inspectiongroup.PrepareGroupMigration(ctx, store, legacy, selected)
}

// RequireSelected checks both alternatives under the same bootstrap lease
// as the migration journal that selects the authoritative successor.
func RequireSelected(t *testing.T, root string, store *taskdir.Store, expected supervisorref.SupervisorRef) {
	t.Helper()
	err := pueue.WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		pending, pendingErr := generationhistory.Pending(root)
		if pendingErr != nil {
			return pendingErr
		}
		if !pending {
			t.Fatal("busy migration lost its durable successor selection")
		}
		proposals, proposalErr := inspectiongroup.PreparedGroupMigrationSuccessors(ctx, store)
		if proposalErr != nil {
			return proposalErr
		}
		if len(proposals) != 2 {
			t.Fatalf("fixture must retain two distinct successor proposals: %d", len(proposals))
		}
		selected, selectErr := selection.PendingWithLock(root, proposals)
		if selectErr != nil {
			return selectErr
		}
		if selected != expected {
			t.Fatalf("busy migration selected a different proposal: %+v", selected)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
