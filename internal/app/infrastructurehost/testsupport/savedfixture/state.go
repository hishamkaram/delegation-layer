package savedfixture

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

type State struct {
	Store   *taskdir.Store
	Source  infrabinding.SavedBindingSource
	Binding supervisorref.SupervisorRef
	Slot    string
}

func New(t *testing.T, kind infrabinding.SavedBindingKind, private bool) State {
	t.Helper()
	if kind == infrabinding.SavedBindingWorkspaceRequest {
		return newInfrastructureWorkspaceBindingFixture(t, private)
	}
	store := supervisorfixtureinspection.NewInspectionStore(t)
	config := supervisorroot.ConfigPath(store.Root)
	if !private {
		config = "/external/pueue.yml"
	}
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("c", 32), false, nil, config)
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	_, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	recordID, slot := "", filepath.Join(td.Dir, "meta.json")
	switch kind {
	case infrabinding.SavedBindingTaskSubmission:
		permit, prepareErr := td.PrepareSubmission(meta.SupervisorConfig)
		if prepareErr != nil {
			t.Fatal(prepareErr)
		}
		if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
			t.Fatal(err)
		}
		slot = filepath.Join(td.Dir, "submit.json")
	case infrabinding.SavedBindingTaskStop:
		recordID = strings.Repeat("d", 32)
		permit, prepareErr := td.PrepareStop(recordID, "user", time.Time{})
		if prepareErr != nil {
			t.Fatal(prepareErr)
		}
		if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
			t.Fatal(err)
		}
		slot = filepath.Join(td.Dir, "stop", recordID+".request.json")
	case infrabinding.SavedBindingTaskMetadata:
	case infrabinding.SavedBindingWorkspaceRequest:
		t.Fatal("workspace fixture must use its operation reader")
	default:
		t.Fatal("unknown fixture source")
	}
	return makeInfrastructureSavedBindingFixture(t, store, infrabinding.SavedBindingSource{Kind: kind, OwnerID: td.TaskID, RecordID: recordID}, meta.SupervisorConfig, slot)
}

func makeInfrastructureSavedBindingFixture(t *testing.T, store *taskdir.Store, source infrabinding.SavedBindingSource, binding supervisorref.SupervisorRef, slot string) State {
	t.Helper()
	digest, err := infrabinding.SavedBindingDigest(binding)
	if err != nil {
		t.Fatal(err)
	}
	source.RootID, source.BindingSHA256 = store.RootID, digest
	return State{Store: store, Binding: binding, Slot: slot, Source: source}
}

func newInfrastructureWorkspaceBindingFixture(t *testing.T, private bool) State {
	t.Helper()
	store, operation := operationfixture.NewOperation(t)
	if !private {
		request := operation.Request()
		request.OperationID = strings.Repeat("e", 32)
		request.Supervisor.ConfigPath = "/external/pueue.yml"
		var err error
		operation, err = workspaceoperation.OpenOperation(t.Context(), store, request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := operation.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	request := operation.Request()
	return makeInfrastructureSavedBindingFixture(t, store, infrabinding.SavedBindingSource{Kind: infrabinding.SavedBindingWorkspaceRequest, OwnerID: request.OperationID}, request.Supervisor,
		filepath.Join(store.Root, "workspace-operations", request.OperationID, "request.json"))
}
