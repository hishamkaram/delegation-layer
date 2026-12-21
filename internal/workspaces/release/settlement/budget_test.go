package settlement

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestSeededWorkspaceRemovalUsesImmutableReleaseActionBudget(t *testing.T) {
	_, resource := resourcefixture.NewFinalizeFixture(t)
	actionID := strings.Repeat("6", 32)
	if _, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: actionID,
		Discard: true, BudgetNanos: int64(23 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: actionID, Discard: true}
	if err := resource.RecordRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	budget, err := workspaceReleaseBudget(t.Context(), resource, release)
	if err != nil || budget != 23*time.Second {
		t.Fatalf("removal budget=%v err=%v, want 23s", budget, err)
	}
	release.Discard = false
	if _, err := workspaceReleaseBudget(t.Context(), resource, release); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("release discard mismatch error=%v, want identity mismatch", err)
	}
}
