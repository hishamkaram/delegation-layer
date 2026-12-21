package upgradefixture

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	repairinspectionqueue "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/inspectionqueue"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type QueuedInspectionUpgradeFixture struct {
	Store       *taskdir.Store
	Supervisor  *pueue.Client
	Request     taskspec.TaskRecord
	Binding     inspectioncontract.Binding
	Replacement queueprotocol.RunnerCommandReplacement
	OldRunner   string
	LogPath     string
}

func NewQueuedInspectionUpgradeFixture(t *testing.T) QueuedInspectionUpgradeFixture {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	supervisor, logPath := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	oldSource := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	supervisorfixtureexecutable.WriteExecutable(t, oldSource, "old inspection worker")
	oldRunner := oldSource
	// This is historical executable identity data, never a fixture byte hash.
	digest := strings.Repeat("b", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: strings.Repeat("a", 64),
		HelperExecutable: "/usr/bin/true", HelperSHA256: strings.Repeat("a", 64),
		WorkerExecutable: oldRunner, WorkerSHA256: digest,
		RunnerOwnership: taskmeta.RunnerOwnershipManaged,
		Supervisor:      supervisor.Binding(),
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	binding := operation.Request().Binding
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.TaskID}
	label := identity.Label()
	job := queuestatus.Job{ID: 17, Label: &label, Group: identity.Group(), State: queueprotocol.StateQueued}
	replacement, eligible, err := repairinspectionqueue.PrepareQueuedInspectionRunnerCommand(context.Background(), store, supervisor, job, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !eligible {
		t.Fatal("managed inspection worker was not eligible for queue migration")
	}
	newSource := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	supervisorfixtureexecutable.WriteExecutable(t, newSource, "new inspection worker")
	replacement.NewRunner = newSource
	return QueuedInspectionUpgradeFixture{
		Store: store, Supervisor: supervisor, Request: request,
		Binding: binding, Replacement: replacement, OldRunner: oldRunner, LogPath: logPath,
	}
}
