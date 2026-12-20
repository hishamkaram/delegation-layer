package testsupport

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// FailedPass records a full generation that an owner
// attempted and failed, so no generation remains runnable.
func FailedPass(t *testing.T, root string, generation uint64) Wake {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int    `json:"schema_version"`
		Requested     uint64 `json:"requested"`
		Attempted     uint64 `json:"attempted"`
		Completed     uint64 `json:"completed"`
		FullRequested uint64 `json:"full_requested"`
		FullCompleted uint64 `json:"full_completed"`
	}{task.SchemaVersion, generation, generation, 0, generation, 0})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(root, ".supervisor", "queue-maintenance.json"), data)
	return Read(t, root)
}
