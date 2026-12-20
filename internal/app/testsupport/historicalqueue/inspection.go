package historicalqueue

import (
	"encoding/json"
	"strconv"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

// WriteTerminalStatus publishes the ended inspection row in the
// status both fixture generations report.
func WriteTerminalStatus(t *testing.T, statusPath string, job queuestatus.Job) {
	t.Helper()
	status, err := json.Marshal(map[string]any{
		"tasks": map[string]any{strconv.FormatInt(job.ID, 10): map[string]any{
			"id": job.ID, "created_at": "2026-10-10T00:00:00Z", "original_command": "inspection-worker", "command": "inspection-worker",
			"path": "/tmp", "envs": map[string]string{}, "group": job.Group, "dependencies": []int64{}, "priority": 0,
			"label": *job.Label, "status": admissioncleanupfixture.CleanupTestTerminalState(true),
		}},
		"groups": map[string]any{
			"default": map[string]any{"status": "Running", "parallel_tasks": 0},
			job.Group: map[string]any{"status": "Running", "parallel_tasks": 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, statusPath, status)
}
