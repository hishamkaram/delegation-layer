package historicalqueue

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// WithCleanup replaces the historical fixture's empty-queue
// stubs with the production application callbacks.
func WithCleanup(options pueue.Options) pueue.Options {
	options.SuccessfulCleanupAuthorizer = queuecleanup.AuthorizeSuccessful
	options.PrivateTerminalEvidencePreparer = queuecleanup.PrepareTerminal
	options.PrivateMigrationAuthorizer = migrationqueue.Authorize
	options.PrivateTerminalCustodyReleaser = queuecleanup.ReleaseCustody
	return options
}

func PrepareTerminalEvidence(t *testing.T, root string, store *taskdir.Store, predecessor supervisorref.SupervisorRef, operation *inspectionop.Operation, job queuestatus.Job) {
	t.Helper()
	if err := pueue.WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		return queuecleanup.New().PrepareEndedInspectionEvidence(ctx, store, supervisorgeneration.InspectionGroup(store.RootID, predecessor), operation.Request().TaskID, job)
	}); err != nil {
		t.Fatal(err)
	}
}
