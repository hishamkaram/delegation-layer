package historicalgroup

import (
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Request(rootID string, supervisor supervisorref.SupervisorRef) grouprecord.GroupRequestRecord {
	return grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		Supervisor:    supervisor,
		Name:          (queueprotocol.InspectionIdentity{RootID: rootID}).Group(),
		ParallelTasks: 1,
	}
}

func Open(t *testing.T, store *taskdir.Store, supervisor supervisorref.SupervisorRef) {
	t.Helper()
	group, err := inspectiongroup.OpenGroup(store, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
}
