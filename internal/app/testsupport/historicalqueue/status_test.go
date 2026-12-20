package historicalqueue

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestEndedPreservesReceiptID(t *testing.T) {
	file := filepath.Join(t.TempDir(), "status.json")
	const id int64 = 23
	Ended(t, file, taskspec.TaskRecord{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}, id)
	jobs, err := status.ParseStatus(testfile.Read(t, file), "4.0.4")
	if err != nil || len(jobs) != 1 || jobs[0].ID != id || jobs[0].State != protocol.StateEnded || !jobs[0].Succeeded {
		t.Fatalf("ended queue for ID %d = %+v, err %v", id, jobs, err)
	}
}
