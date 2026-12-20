package runnerqueue

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

func TestQueueRowUsesReceiptID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(*testing.T, string, string, string, int64)
		want  protocol.State
	}{
		{"running", Running, protocol.StateRunning},
		{"stashed", Stashed, protocol.StateStashed},
		{"killed", Killed, protocol.StateEnded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "status.json")
			const id int64 = 19
			tc.write(t, file, strings.Repeat("a", 32), strings.Repeat("b", 32), id)
			jobs, err := status.ParseStatus(testfile.Read(t, file), "4.0.4")
			if err != nil || len(jobs) != 1 || jobs[0].ID != id || jobs[0].State != tc.want {
				t.Fatalf("queue for ID %d = %+v, err %v", id, jobs, err)
			}
		})
	}
}
