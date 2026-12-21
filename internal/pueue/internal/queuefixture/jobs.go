package queuefixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

const StatusTime = "2026-09-13T20:00:00.123456789Z"

func StatusPayload(t *testing.T, jobs map[string]any, groups map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"tasks": jobs, "groups": groups})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func StatusJob(id int64, label any, state map[string]any) map[string]any {
	return map[string]any{
		"id": id, "created_at": StatusTime,
		"original_command": "runner --root /tmp/task", "command": "runner --root /tmp/task",
		"path": "/tmp", "envs": map[string]string{}, "group": "default",
		"dependencies": []int64{}, "priority": int32(0), "label": label, "status": state,
	}
}

func Running() map[string]any {
	return map[string]any{"Running": map[string]any{"enqueued_at": StatusTime, "start": StatusTime}}
}

func Done(result any) map[string]any {
	return map[string]any{"Done": map[string]any{"enqueued_at": StatusTime, "start": StatusTime, "end": StatusTime, "result": result}}
}

func LargeQueue(t *testing.T, ended int) ([]byte, queuestatus.QueueSnapshot) {
	t.Helper()
	jobs := make(map[string]any, 200)
	want := queuestatus.QueueSnapshot{Groups: map[string]queuestatus.Group{"default": {Status: "Running", ParallelTasks: 200}}}
	path := strings.Repeat("p", 6000)
	for id := range int64(200) {
		label := "job-" + strconv.FormatInt(id, 10)
		state := Running()
		projected := queuestatus.Job{ID: id, Label: &label, State: protocol.StateRunning, Group: "default"}
		if id < int64(ended) {
			state = Done("Success")
			projected.State = protocol.StateEnded
			projected.Succeeded = true
		}
		projected = queuestatus.WithOriginalCommand(projected, "runner --root /tmp/task")
		job := StatusJob(id, label, state)
		job["envs"] = map[string]string{"PATH": path}
		jobs[strconv.FormatInt(id, 10)] = job
		want.Jobs = append(want.Jobs, projected)
	}
	return StatusPayload(t, jobs, map[string]any{
		"default": map[string]any{"status": "Running", "parallel_tasks": 200},
	}), want
}

func PayloadFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
