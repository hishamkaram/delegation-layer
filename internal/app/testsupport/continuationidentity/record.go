package continuationidentity

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Record(t *testing.T, td *taskdir.TaskDir, provider, conversationID string) error {
	t.Helper()
	// A failed receipt or identity assertion still owes Close, which releases
	// any runner or admission lease. Callers close explicitly after success.
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		return err
	}
	submission, err := historicaltask.Consume(permit)
	if err != nil {
		return err
	}
	id := int64(7)
	observation := queueobservation.Observation{
		Matched: true, State: queueprotocol.StateRunning, Binding: meta.SupervisorConfig, NumericTaskID: id,
		Identity: queueprotocol.Identity{
			RootID: submission.RootID, TaskID: submission.TaskID,
			SpecSHA256: submission.SpecSHA256, MetaSHA256: submission.MetaSHA256, NumericTaskID: &id,
		},
	}
	receipt, err := observation.Receipt()
	if err != nil {
		return err
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		return err
	}
	start, err := td.PrepareStart(0)
	if err != nil {
		return err
	}
	if err = start.Consume(); err != nil {
		return err
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: provider, ConversationID: conversationID}); err != nil {
		return err
	}
	return start.Release()
}
