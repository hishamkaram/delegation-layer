package tasklifecycle

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestContinuationRetainsRecordedPermissionAndIntent(t *testing.T) {
	for _, intent := range []*task.PermissionIntent{nil, {Policy: "gateway-v2"}, {Policy: "gateway-v2", Requested: "read-only"}} {
		mode := "read-only"
		if intent != nil && intent.Requested == "" {
			mode = "unrestricted"
		}
		saved := task.TaskConfig{Permission: mode, PermissionIntent: intent, Budget: "1s"}
		continued := ContinuationConfig(saved, task.TaskConfig{Permission: "workspace-write", Budget: "2s", PermissionIntent: &task.PermissionIntent{Policy: "gateway-v2", Requested: "workspace-write"}})
		if continued.Permission != mode || continued.Budget != "2s" {
			t.Fatalf("continuation redefaulted: %+v", continued)
		}
		if intent == nil {
			if continued.PermissionIntent != nil {
				t.Fatal("legacy request provenance invented")
			}
			continue
		}
		if continued.PermissionIntent == intent || *continued.PermissionIntent != *intent {
			t.Fatal("continuation changed/shared predecessor intent")
		}
	}
	context := &task.ConnectorContext{RootToken: "root", Project: task.DirectoryIdentity{Kind: task.PathDirectoryBinding, Path: "/saved"}, DevicePath: &task.DevicePathConstraint{Version: 1}}
	changed := context.Clone()
	changed.DevicePath = nil
	if _, err := guardedContinuationContext(context, changed); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatal("guarded continuation ignored device scope conflict", err)
	}
}
