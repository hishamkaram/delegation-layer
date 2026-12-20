package historicalqueue

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Ended(t *testing.T, path string, request taskspec.TaskRecord, numericID int64) {
	t.Helper()
	runnerqueue.Running(t, path, request.RootID, request.TaskID, numericID)
	var status struct {
		Tasks  map[int64]map[string]json.RawMessage `json:"tasks"`
		Groups map[string]json.RawMessage           `json:"groups"`
	}
	if err := json.Unmarshal(testfile.Read(t, path), &status); err != nil {
		t.Fatal(err)
	}
	status.Tasks[numericID]["status"] = json.RawMessage(`{"Done":{"enqueued_at":"2026-09-14T00:00:00.123456789Z","start":"2026-09-14T00:00:00.123456789Z","end":"2026-09-14T00:00:01.123456789Z","result":"Success"}}`)
	status.Groups["default"] = json.RawMessage(`{"status":"Running","parallel_tasks":0}`)
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func AddGroup(path, groupName string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var status map[string]json.RawMessage
	if err = json.Unmarshal(data, &status); err != nil {
		return err
	}
	var groups map[string]json.RawMessage
	if err = json.Unmarshal(status["groups"], &groups); err != nil {
		return err
	}
	group, err := json.Marshal(map[string]any{"status": "Running", "parallel_tasks": 1})
	if err != nil {
		return err
	}
	groups[groupName] = group
	status["groups"], err = json.Marshal(groups)
	if err != nil {
		return err
	}
	data, err = json.Marshal(status)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
