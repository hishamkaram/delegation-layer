package groupmigration

import (
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Publish(t *testing.T, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord) {
	t.Helper()
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), store, legacy, successor); err != nil {
		t.Fatal(err)
	}
	if err := inspectiongroup.CompleteGroupMigration(t.Context(), store, legacy, successor); err != nil {
		t.Fatal(err)
	}
}
