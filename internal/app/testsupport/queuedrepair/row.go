package queuedrepair

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

type Predecessor struct {
	Files                         historicalpair.Files
	Transition                    historicalstate.Transition
	Provider, Runner, Client, Cwd string
}

type Row struct {
	Request    taskspec.TaskRecord
	Brief      []byte
	td         *taskdir.TaskDir
	meta       []byte
	Before     map[string]string
	scheduling []byte
	history    []byte
}

// The additional row is genuinely submitted to the canonical task store under
// A. The finite CLI models Pueue's exact edit/readback protocol, never execution.
func (p Predecessor) Prepare(t *testing.T, owner *componentfixture.Owner, store *taskdir.Store) Row {
	t.Helper()
	brief := []byte("queued task admitted by predecessor A")
	request := historicaltask.Record(store.RootID, p.Cwd, brief)
	request.TaskID = strings.Repeat("c", 32)
	oldRunner := filepath.Join(p.Files.Directory, "old-installed-runner")
	execfixture.WriteExecutable(t, oldRunner, "#!/bin/sh\nexit 0\n")
	profile := fixtureturn.ExecutionProfile(&request, p.Provider, nil)
	meta := tasktaskmeta.NewMeta(request, profile, p.Transition.Predecessor, oldRunner, metarecord.RunnerOwnershipManaged, "historical-queued-runner")
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	owner.OwnTask(td)
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(p.Transition.Predecessor)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := historicaltask.Consume(permit)
	if err != nil {
		t.Fatal(err)
	}
	id := int64(8)
	observation := queueobservation.Observation{
		Matched: true, State: queueprotocol.StateQueued, Binding: p.Transition.Predecessor, NumericTaskID: id,
		Identity: queueprotocol.Identity{RootID: request.RootID, TaskID: request.TaskID, SpecSHA256: submission.SpecSHA256, MetaSHA256: submission.MetaSHA256, NumericTaskID: &id},
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	oldCommand := fmt.Sprintf("%s --root %s %s", oldRunner, p.Files.Root, request.TaskID)
	newCommand := fmt.Sprintf("%s --root %s %s", p.Runner, p.Files.Root, request.TaskID)
	Edit{Label: submission.Label, Old: oldCommand, New: newCommand}.Install(t, p.Files, p.Client, request)
	if err = schedulingfixture.Write(p.Files.Root, p.Transition.Successor, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
		t.Fatal(err)
	}
	scheduling := testfile.Read(t, schedulingreceipt.Path(p.Files.Root))
	schedulingreceipt.DropCapability(t, p.Files.Root)
	return Row{
		Request: request, Brief: brief, td: td,
		meta: testfile.Read(t, filepath.Join(td.Dir, "meta.json")), Before: Snapshot(t, p.Files.Root),
		scheduling: scheduling, history: testfile.Read(t, filepath.Join(p.Files.Root, ".supervisor", "migration-history.json")),
	}
}

func (queued Row) RequireEvidence(t *testing.T, files historicalpair.Files) {
	t.Helper()
	testfile.Require(t, files.Status, testfile.Read(t, filepath.Join(files.Directory, "queued-after.json")))
	queued.RequireMetadata(t)
	testfile.Require(t, schedulingreceipt.Path(files.Root), queued.scheduling)
	queued.RequireHistory(t, files.Root)
}

func (queued Row) RequireMetadata(t *testing.T) {
	t.Helper()
	testfile.Require(t, filepath.Join(queued.td.Dir, "meta.json"), queued.meta)
}

func (queued Row) RequireHistory(t *testing.T, root string) {
	t.Helper()
	testfile.Require(t, filepath.Join(root, ".supervisor", "migration-history.json"), queued.history)
}
