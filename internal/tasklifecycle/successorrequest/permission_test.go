package successorrequest

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorguard"
)

func TestContinuationRetainsRecordedPermissionAndIntent(t *testing.T) {
	for _, intent := range []*taskpermission.PermissionIntent{nil, {Policy: "gateway-v2"}, {Policy: "gateway-v2", Requested: "read-only"}} {
		mode := "read-only"
		if intent != nil && intent.Requested == "" {
			mode = "unrestricted"
		}
		saved := taskrequest.TaskConfig{Permission: mode, PermissionIntent: intent, Budget: "1s"}
		continued := ContinuationConfig(saved, taskrequest.TaskConfig{Permission: "workspace-write", Budget: "2s", PermissionIntent: &taskpermission.PermissionIntent{Policy: "gateway-v2", Requested: "workspace-write"}}, false)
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
	context := &taskconnector.ConnectorContext{RootToken: "root", Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: "/saved"}, DevicePath: &taskconnector.DevicePathConstraint{Version: 1}}
	changed := context.Clone()
	changed.DevicePath = nil
	if _, err := successorguard.Binding(context, changed); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatal("guarded continuation ignored device scope conflict", err)
	}
}
