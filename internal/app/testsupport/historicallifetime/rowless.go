package historicallifetime

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RecordRowless writes synthetic closure evidence only after the caller
// established the ordinary task was blocking maintenance. No OS or queue
// observation is inferred from this journal.
func RecordRowless(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, record historicaltask.Evidence) {
	t.Helper()
	Record(t, td)
	observation, err := store.ReadTaskExecutionClosureContext(t.Context(), record.Request.TaskID)
	if err != nil || observation.Proof == nil {
		t.Fatalf("synthetic task closure DATA is unreadable: observation=%+v err=%v", observation, err)
	}
	owner, err := td.TryAcquireLifetimeOwnerContext(t.Context())
	if owner != nil {
		t.Cleanup(func() {
			if releaseErr := owner.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		})
	}
	if err != nil || owner == nil {
		t.Fatalf("synthetic task lifetime writer retained its owner: %v", err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}
