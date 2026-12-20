package queuedstatus

import (
	"encoding/json"
	"os"
	"testing"
)

func Write(t *testing.T, path, label, workspace string) {
	t.Helper()
	const timestamp = "2026-09-13T20:00:00.123456789Z"
	data, err := json.Marshal(map[string]any{
		"tasks": map[string]any{"7": map[string]any{
			"id": int64(7), "created_at": timestamp,
			"original_command": "an unrelated queued command", "command": "an unrelated queued command",
			"path": workspace, "envs": map[string]string{}, "group": "default",
			"dependencies": []int64{}, "priority": int32(0), "label": label,
			"status": map[string]any{"Queued": map[string]string{"enqueued_at": timestamp}},
		}},
		"groups": map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
