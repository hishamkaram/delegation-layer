package binding_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
)

func TestCheckpointCreationIntentBindsRequestFields(t *testing.T) {
	store := checkpointtest.NewStore(t)
	selection := checkpointtest.OrdinarySelection()
	subject, err := wsbinding.CheckpointIntentSubject("", strings.Repeat("9", 32), selection)
	if err != nil {
		t.Fatal(err)
	}
	other := selection
	other.Cwd = "/repo/other"
	request := checkpointfixture.CheckpointOperationRequest(store, strings.Repeat("2", 32), workspace.OperationCheckpoint, "", subject, &other, time.Now().Add(time.Hour))
	forged := checkpointfixture.OpenCheckpointOperation(t, store, request)
	if err = wsbinding.ValidateCheckpointAction(t.Context(), store, forged); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("subject from another selection = %v, want identity mismatch", err)
	}
	if err = wssubmission.SubmitOperation(t.Context(), store, forged, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("forged creation submission = %v, want refusal before any runtime use", err)
	}
	if _, _, err = wsresult.AcceptedOperation(t.Context(), store, forged); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("forged creation acceptance = %v, want identity mismatch", err)
	}
}
