package runnerqueue

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func Configure(t *testing.T, executable, configPath, statusPath, base string) {
	t.Helper()
	script := "#!/bin/sh\nset -eu\ncase \"${3-}\" in\n  --version) printf '%s\\n' 'pueue 4.0.4' ;;\n  status) /bin/cat \"$RUNNER_STATUS_PATH\" ;;\n  parallel) [ \"${4-}\" = 0 ] ;;\n  *) exit 64 ;;\nesac\n"
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	shared := map[string]any{
		"pueue_directory":    filepath.Join(base, "data"),
		"runtime_directory":  filepath.Join(base, "run"),
		"unix_socket_path":   filepath.Join(base, "socket"),
		"alias_file":         filepath.Join(base, "aliases"),
		"pid_path":           filepath.Join(base, "pid"),
		"shared_secret_path": filepath.Join(base, "secret"),
		"daemon_cert":        filepath.Join(base, "cert"),
		"daemon_key":         filepath.Join(base, "key"),
	}
	data, err := json.Marshal(map[string]any{"shared": shared})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(statusPath, []byte(`{"tasks":{},"groups":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

const statusTime = "2026-09-14T00:00:00.123456789Z"

func Running(t *testing.T, path, rootID, taskID string, numericID int64) {
	t.Helper()
	write(t, path, rootID, taskID, numericID, map[string]any{"Running": map[string]any{"enqueued_at": statusTime, "start": statusTime}})
}

func Stashed(t *testing.T, path, rootID, taskID string, numericID int64) {
	t.Helper()
	write(t, path, rootID, taskID, numericID, map[string]any{"Stashed": map[string]any{"enqueue_at": nil}})
}

// Killed publishes the Done row for a job interrupted by a machine reboot.
func Killed(t *testing.T, path, rootID, taskID string, numericID int64) {
	t.Helper()
	write(t, path, rootID, taskID, numericID, map[string]any{"Done": map[string]any{"enqueued_at": statusTime, "start": statusTime, "end": statusTime, "result": "Killed"}})
}

func write(t *testing.T, path, rootID, taskID string, numericID int64, status map[string]any) {
	t.Helper()

	label := fmt.Sprintf("delegate:%s:%s", rootID, taskID)
	job := map[string]any{
		"id": numericID, "created_at": statusTime, "original_command": "runner", "command": "runner", "path": "/tmp", "envs": map[string]string{}, "group": "default", "dependencies": []int64{}, "priority": int32(0), "label": label,
		"status": status,
	}
	data, err := json.Marshal(map[string]any{"tasks": map[int64]any{numericID: job}, "groups": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
