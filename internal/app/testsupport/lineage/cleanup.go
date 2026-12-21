package lineage

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
)

func ReleaseAndForget(t *testing.T, lineage Repository, resource *workspaceresource.Resource) {
	t.Helper()
	ctx := lineage.Scope.Context
	release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("5", 32)}
	if err := resource.RecordRelease(ctx, release); err != nil {
		t.Fatal(err)
	}
	if err := lineage.Action(t, lineage.Store, resource, workspace.OperationRemove); err != nil {
		t.Fatalf("release cleanup: %v", err)
	}
	if err := resource.RecordRemoved(ctx, release.OperationID); err != nil {
		t.Fatal(err)
	}
	intent, err := workspaceforget.EnsureForgetIntent(ctx, lineage.Store, resource, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = lineage.Action(t, lineage.Store, resource, workspace.OperationForget); err != nil {
		t.Fatalf("forget %d refs: %v", len(intent.Refs), err)
	}
}
