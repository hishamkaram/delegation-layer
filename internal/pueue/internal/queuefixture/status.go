package queuefixture

import (
	"os"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
)

func WriteStatus(t *testing.T, path, rootID, taskID string, id int64, state protocol.State) {
	t.Helper()
	var status map[string]any
	switch state {
	case protocol.StateStashed:
		status = map[string]any{"Stashed": map[string]any{"enqueue_at": nil}}
	case protocol.StateQueued:
		status = map[string]any{"Queued": map[string]any{"enqueued_at": StatusTime}}
	case protocol.StateRunning:
		status = Running()
	case protocol.StateEnded:
		status = Done("Success")
	case protocol.StateUnknown:
		t.Fatalf("unknown status cannot be rendered as a positive row")
	default:
		t.Fatalf("unsupported test status %q", state)
	}
	label := "delegate:" + rootID + ":" + taskID
	data := StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): StatusJob(id, label, status)}, map[string]any{})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func WriteRunningTask(t *testing.T, path string, submission *tasksubmit.SubmitRecord, id int64) {
	t.Helper()
	state := Running()
	job := StatusJob(id, "delegate:"+submission.RootID+":"+submission.TaskID, state)
	data := StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
