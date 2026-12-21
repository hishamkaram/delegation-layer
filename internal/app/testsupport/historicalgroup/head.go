package historicalgroup

import (
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Head(t *testing.T, store *taskdir.Store) grouprecord.GroupRequestRecord {
	t.Helper()
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || migrated {
		t.Fatalf("fixture has no fresh historical group head: migrated=%t err=%v", migrated, err)
	}
	RequireUnchanged(t, store, head)
	return head
}

func RequireUnchanged(t *testing.T, store *taskdir.Store, before grouprecord.GroupRequestRecord) {
	t.Helper()
	if pending, err := inspectiongroup.GroupMigrationPending(t.Context(), store); err != nil || pending {
		t.Fatalf("refused migration left an inspection proposal: pending=%t err=%v", pending, err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || migrated || head != before {
		t.Fatalf("refused migration changed historical inspection head: migrated=%t head=%+v err=%v", migrated, head, err)
	}
}
