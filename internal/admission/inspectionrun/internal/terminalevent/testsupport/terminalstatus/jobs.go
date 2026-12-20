package terminalstatus

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Write(t *testing.T, store *taskdir.Store, jobs []queuestatus.Job) {
	t.Helper()
	tasks := make(map[string]any, len(jobs))
	groups := make(map[string]any)
	for _, job := range jobs {
		if job.Label == nil {
			t.Fatal("terminal-event status requires a job label")
		}
		parallelTasks := uint64(1)
		if job.Group == "default" {
			parallelTasks = 0
		}
		tasks[strconv.FormatInt(job.ID, 10)] = map[string]any{
			"id": job.ID, "created_at": "2026-10-10T00:00:00Z", "original_command": "inspection-worker", "command": "inspection-worker",
			"path": "/tmp", "envs": map[string]string{}, "group": job.Group, "dependencies": []int64{}, "priority": 0,
			"label": *job.Label, "status": admissioneventfixture.TerminalEventDoneState(job.Succeeded),
		}
		groups[job.Group] = map[string]any{"status": "Running", "parallel_tasks": parallelTasks}
	}
	status, err := json.Marshal(map[string]any{"tasks": tasks, "groups": groups})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, ".supervisor", "terminal-event-status.json"), status, 0o600); err != nil {
		t.Fatal(err)
	}
}
