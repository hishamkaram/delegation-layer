package rowfixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// Stashed and Ended are the row states a fake
// supervisor reports.
const (
	Stashed = `{"Stashed":{"enqueue_at":null}}`
	Ended   = `{"Done":{"enqueued_at":"2026-09-14T00:00:00.123456789Z","start":"2026-09-14T00:00:00.123456789Z","end":"2026-09-14T00:00:01.123456789Z","result":"Success"}}`
)

// fakeSupervisorTask binds an external fake supervisor whose status reports
// one row with numeric ID 7 for the task in rowStatus and which logs each
// enqueue.
func fakeSupervisorTask(t *testing.T, rootID, taskID, rowStatus string, failFirstStatus bool) (*pueue.Client, pueue.Options, string) {
	t.Helper()
	base := socketfixture.TempRoot(t)
	executable, configPath := filepath.Join(base, "pueue"), filepath.Join(base, "pueue.json")
	statusPath, commandLog := filepath.Join(base, "status.json"), filepath.Join(base, "commands.log")
	supervisorfixtureexecutable.WriteExecutable(t, executable, `#!/bin/sh
set -eu
command=
help=false
for arg in "$@"; do
  case "$arg" in
    --version|status|add|enqueue) command="$arg" ;;
    --help) help=true ;;
  esac
done
if [ "$help" = true ]; then
  command="${command}-help"
fi
printf '%s\n' "$command" >> "$FAKE_COMMAND_LOG"
case "$command" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  status)
    if [ "$FAKE_FAIL_FIRST_STATUS" = true ]; then
      statuses=0
      while IFS= read -r entry; do
        if [ "$entry" = status ]; then statuses=$((statuses + 1)); fi
      done < "$FAKE_COMMAND_LOG"
      if [ "$statuses" = 1 ]; then exit 71; fi
    fi
    cat "$FAKE_STATUS_PATH" ;;
  add-help) printf '%s\n' '--stashed --print-task-id' ;;
  enqueue-help) printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...' ;;
  enqueue) ;;
  *) exit 64 ;;
esac
`)
	shared := map[string]string{}
	for key, name := range map[string]string{"pueue_directory": "data", "runtime_directory": "runtime", "unix_socket_path": "runtime/pueue.sock", "alias_file": "aliases", "pid_path": "runtime/pueue.pid", "shared_secret_path": "secret", "daemon_cert": "cert", "daemon_key": "key"} {
		shared[key] = filepath.Join(base, name)
	}
	WriteJSON(t, configPath, map[string]any{"shared": shared})
	const statusTime = "2026-09-14T00:00:00.123456789Z"
	job := map[string]any{
		"id": 7, "created_at": statusTime, "original_command": "runner", "command": "runner", "path": "/tmp", "envs": map[string]string{}, "group": "default", "dependencies": []int64{}, "priority": 0,
		"label": fmt.Sprintf("delegate:%s:%s", rootID, taskID), "status": json.RawMessage(rowStatus),
	}
	WriteJSON(t, statusPath, map[string]any{"tasks": map[string]any{"7": job}, "groups": map[string]any{}})
	options := pueue.Options{
		Environment: append(pueueenv.From(os.Environ()), "FAKE_COMMAND_LOG="+commandLog, "FAKE_STATUS_PATH="+statusPath,
			fmt.Sprintf("FAKE_FAIL_FIRST_STATUS=%t", failFirstStatus)),
		ObservationTimeout: pueue.DefaultObservationTimeout,
	}
	client, err := pueue.Bind(t.Context(), executable, configPath, options)
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, options, commandLog
}

// BoundTask creates a task like template whose metadata
// records the binding of a fake supervisor reporting its row in rowStatus.
func BoundTask(t *testing.T, store *taskdir.Store, template *taskdir.TaskDir, rowStatus string) (*taskdir.TaskDir, *taskspec.TaskRecord, *pueue.Client, pueue.Options, string) {
	t.Helper()
	return boundTask(t, store, template, rowStatus, false)
}

// BoundQueuedAfterStatusFailure reports queued row 7 only after the first
// status command has exited with code 71 without returning a snapshot.
func BoundQueuedAfterStatusFailure(t *testing.T, store *taskdir.Store, template *taskdir.TaskDir) (*taskdir.TaskDir, *taskspec.TaskRecord, *pueue.Client, string) {
	t.Helper()
	const queued = `{"Queued":{"enqueued_at":"2026-09-14T00:00:00.123456789Z"}}`
	td, req, client, _, log := boundTask(t, store, template, queued, true)
	return td, req, client, log
}

func boundTask(t *testing.T, store *taskdir.Store, template *taskdir.TaskDir, rowStatus string, failFirstStatus bool) (*taskdir.TaskDir, *taskspec.TaskRecord, *pueue.Client, pueue.Options, string) {
	t.Helper()
	req, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	brief, err := template.ReadBrief()
	if err != nil {
		t.Fatal(err)
	}
	taskID := strings.Repeat("e", 32)
	client, options, commandLog := fakeSupervisorTask(t, req.RootID, taskID, rowStatus, failFirstStatus)
	boundReq, boundMeta := *req, *meta
	boundReq.TaskID, boundMeta.TaskID, boundMeta.SupervisorConfig = taskID, taskID, client.Binding()
	td, err := store.CreateTask(taskID, &boundReq, brief, &boundMeta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return td, &boundReq, client, options, commandLog
}

func WriteJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func CommandCount(t *testing.T, path, command string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range strings.Split(string(data), "\n") {
		if entry == command {
			count++
		}
	}
	return count
}
