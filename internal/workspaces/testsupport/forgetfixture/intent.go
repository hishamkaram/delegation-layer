package forgetfixture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func Prepare(t *testing.T, fixture *recoveryfixture.RecoveryFixture) string {
	t.Helper()
	releaseID := strings.Repeat("e", 32)
	forgetID := strings.Repeat("f", 32)
	if err := fixture.Resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: releaseID}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Resource.RecordRemoved(t.Context(), releaseID); err != nil {
		t.Fatal(err)
	}
	intent := forgetcontract.ForgetIntent{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: forgetID, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	return forgetID
}
