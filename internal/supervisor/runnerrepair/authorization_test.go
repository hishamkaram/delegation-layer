package runnerrepair

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/inspectionqueue"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestExplicitInspectionWorkerCannotBeAuthorizedForMigration(t *testing.T) {
	store := fixtureinspection.NewInspectionStore(t)
	request := fixtureinspection.NewInspectionRequest(t, store)
	supervisor, _ := fixtureinspection.NewBlockingSupervisor(t, store.RootID)
	source := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	fixtureexecutable.WriteExecutable(t, source, "explicit custom runner")
	worker := source
	digest := strings.Repeat("b", 64) // historical identity data
	binding := inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: strings.Repeat("a", 64),
		HelperExecutable: "/usr/bin/true", HelperSHA256: strings.Repeat("a", 64),
		WorkerExecutable: worker, WorkerSHA256: digest, RunnerOwnership: taskmeta.RunnerOwnershipCustom,
		Supervisor: supervisor.Binding(),
	}
	operation, err := inspectionop.OpenOperation(store, request, binding, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = operation.AuthorizeManagedWorkerUpgradeContext(context.Background()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("explicit custom worker created migration authority: %v", err)
	}
	control, err := store.OpenInspection(request.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = control.Put("worker-upgrade.json", inspectioncontract.ManagedWorkerUpgradeRecord{
		SchemaVersion: task.SchemaVersion,
		RequestSHA256: operation.Digest(),
	})
	err = errors.Join(err, control.Close())
	if err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.TaskID}
	label := identity.Label()
	job := queuestatus.Job{ID: 17, Label: &label, Group: identity.Group(), State: queueprotocol.StateQueued}
	if _, eligible, prepareErr := inspectionqueue.PrepareQueuedInspectionRunnerCommand(context.Background(), store, supervisor, job, request.TaskID); prepareErr != nil || eligible {
		t.Fatalf("explicit custom worker was eligible for migration: eligible=%v err=%v", eligible, prepareErr)
	}
	operation, err = inspectionop.LoadOperation(store, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = authorizeInspectionManagedWorker(context.Background(), operation, binding); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("existing migration marker overrode explicit custom ownership: %v", err)
	}
}

func TestPrepareQueuedInspectionRunnerCommandAuthorizesManagedUpgrade(t *testing.T) {
	fixture := newQueuedInspectionUpgradeFixture(t)
	if !fixture.replacement.Inspection || fixture.replacement.OldRunner != fixture.oldRunner || fixture.replacement.Label != (queueprotocol.InspectionIdentity{RootID: fixture.store.RootID, TaskID: fixture.request.TaskID}).Label() {
		t.Fatalf("inspection runner migration = %+v", fixture.replacement)
	}
	wrongGroup := queuestatus.Job{ID: fixture.replacement.NumericID, Label: &fixture.replacement.Label, Group: "default", State: queueprotocol.StateQueued}
	if _, eligible, err := inspectionqueue.PrepareQueuedInspectionRunnerCommand(context.Background(), fixture.store, fixture.supervisor, wrongGroup, fixture.request.TaskID); !errors.Is(err, queueprotocol.ErrBinding) || eligible {
		t.Fatalf("inspection worker in a different group was accepted: eligible=%v err=%v", eligible, err)
	}
}

type queuedInspectionUpgradeFixture struct {
	store       *taskdir.Store
	supervisor  *pueue.Client
	request     taskspec.TaskRecord
	replacement queueprotocol.RunnerCommandReplacement
	oldRunner   string
}

func newQueuedInspectionUpgradeFixture(t *testing.T) queuedInspectionUpgradeFixture {
	t.Helper()
	store := fixtureinspection.NewInspectionStore(t)
	request := fixtureinspection.NewInspectionRequest(t, store)
	supervisor, _ := fixtureinspection.NewBlockingSupervisor(t, store.RootID)
	oldSource := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	fixtureexecutable.WriteExecutable(t, oldSource, "old inspection worker")
	oldRunner := oldSource
	digest := strings.Repeat("b", 64) // historical identity data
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
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.TaskID}
	label := identity.Label()
	job := queuestatus.Job{ID: 17, Label: &label, Group: identity.Group(), State: queueprotocol.StateQueued}
	replacement, eligible, err := inspectionqueue.PrepareQueuedInspectionRunnerCommand(context.Background(), store, supervisor, job, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !eligible {
		t.Fatal("managed inspection worker was not eligible for queue migration")
	}
	newSource := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	fixtureexecutable.WriteExecutable(t, newSource, "new inspection worker")
	replacement.NewRunner = newSource
	return queuedInspectionUpgradeFixture{store: store, supervisor: supervisor, request: request, replacement: replacement, oldRunner: oldRunner}
}
