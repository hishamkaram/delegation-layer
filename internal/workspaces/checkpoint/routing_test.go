package checkpoint

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

type sourceRecordingOperationRuntime struct {
	operationtest.UnavailableRuntime
	store  *taskdir.Store
	source *infrabinding.SavedBindingSource
}

func (r sourceRecordingOperationRuntime) OpenSaved(_ context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	if store != r.store {
		return nil, errors.New("workspace routing replaced actual Store")
	}
	if err := source.ValidateBinding(binding); err != nil {
		return nil, err
	}
	*r.source = source
	return nil, operationtest.ErrUnavailable
}

func TestWorkspaceRecoveryRoutesExactPersistedRequest(t *testing.T) {
	fixture := checkpointtest.NewReserved(t)
	store, request := fixture.Recovery.Store, fixture.Operation.Request()
	var source infrabinding.SavedBindingSource
	runtime := sourceRecordingOperationRuntime{store: store, source: &source}
	_, err := ObserveCheckpoint(t.Context(), store, wssubmission.OperationOptions{Runtime: runtime}, request.OperationID)
	if !errors.Is(err, operationtest.ErrUnavailable) {
		t.Fatalf("workspace recovery did not reach source-aware runtime: %v", err)
	}
	if source.Kind != infrabinding.SavedBindingWorkspaceRequest || source.RootID != request.RootID || source.OwnerID != request.OperationID || source.RecordID != "" {
		t.Fatal("workspace recovery lost immutable request locator")
	}
	if err = source.ValidateBinding(request.Supervisor); err != nil {
		t.Fatal(err)
	}
}
