package supervisor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

// refuseEveryBarrier fails and counts every directory and lock barrier of its
// store.
type refuseEveryBarrier struct {
	faultfixture.BaseFaultInjector
	failure  error
	barriers int
}

func (f *refuseEveryBarrier) refuse() error {
	f.barriers++
	return f.failure
}

func (f *refuseEveryBarrier) OnDirBarrier(string) error           { return f.refuse() }
func (f *refuseEveryBarrier) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *refuseEveryBarrier) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *refuseEveryBarrier) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *refuseEveryBarrier) OnLockParentDirBarrier(string) error { return f.refuse() }
func (f *refuseEveryBarrier) OnFlock(string, int) error           { return nil }

// recordPredecessorGeneration makes legacy a recorded predecessor of the
// returned current private generation of store.
func recordPredecessorGeneration(t *testing.T, store *taskdir.Store, legacy supervisorref.SupervisorRef) (current supervisorref.SupervisorRef, base string) {
	t.Helper()
	current = legacy
	current.ClientExecutable, current.DaemonExecutable = "/installed/next/pueue", "/installed/next/pueued"
	current.ConfigDigest = taskdigest.ComputeSHA256([]byte("next config"))
	current.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("next resolved"))
	current.Endpoint = "unix:" + filepath.Join(store.Root, "next.sock")
	identity := func(binding supervisorref.SupervisorRef) map[string]any {
		return map[string]any{"executable": binding.DaemonExecutable, "sha256": binding.DaemonSHA256, "config_path": binding.ConfigPath, "config_digest": binding.ConfigDigest, "resolved_config_sha256": binding.ResolvedConfigSHA256, "endpoint": binding.Endpoint}
	}
	base = filepath.Dir(legacy.ConfigPath)
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]any{
		"supervisor.identity.json": map[string]any{"schema_version": task.SchemaVersion, "binding": current},
		"daemon.identity.json":     identity(current),
		"migration-history.json": map[string]any{"schema_version": task.SchemaVersion, "migrations": []any{
			map[string]any{"schema_version": task.SchemaVersion, "legacy": identity(legacy), "successor": identity(current), "legacy_pid": 101, "legacy_stopped": true},
		}},
	} {
		data, err := controlrecord.MarshalCanonical(record)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(base, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return current, base
}

// failPrivateBarrier fails the private directory barrier natively. The
// barrier opens base for reading; record reads need only search permission,
// so only the generation proof fails until restore runs.
func failPrivateBarrier(t *testing.T, base string) (restore func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	info, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	restore = func() {
		if chmodErr := os.Chmod(base, info.Mode().Perm()); chmodErr != nil {
			t.Errorf("restore private supervisor directory permissions: %v", chmodErr)
		}
	}
	t.Cleanup(restore)
	if err = os.Chmod(base, 0o300); err != nil {
		t.Fatal(err)
	}
	return restore
}

// The real workspace inspector serves the maintenance report and the cleanup
// owners that act. Observing an ended, closed operation saved on a predecessor
// generation reads its request, receipt, collision check, generation match
// and closure with no barrier, so failing barriers cannot fail the report.
// Proving the same row refuses with uncertain durability while either the
// journal or the private generation records cannot be proven.
func TestInspectPrivateOperationObservesWithoutABarrierAndProvesWhenActing(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	request := operation.Request()
	if err := operation.RecordReceipt(t.Context(), 9); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, store, operation, wsclosure.ReadOperationProof)
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.OperationID, QueueGroup: "default"}
	label := identity.Label()
	job := queuestatus.Job{ID: 9, Label: &label, State: queueprotocol.StateEnded, Group: identity.Group()}
	current, private := recordPredecessorGeneration(t, store, request.Supervisor)
	group := grouprecord.GroupRequestRecord{RootID: store.RootID, Supervisor: current, Name: (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(), ParallelTasks: 1}
	inspect := func(reading taskdir.ControlReading) (bool, error) {
		return InspectPrivateOperation(t.Context(), store, group, request.OperationID, job, reading)
	}
	if found, err := inspect(taskdir.ProveControlReads); err != nil || !found {
		t.Fatalf("acting inspection with every proof available = %t, %v", found, err)
	}

	restore := failPrivateBarrier(t, private)
	fault := &refuseEveryBarrier{failure: errors.New("injected barrier failure")}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	found, err := inspect(taskdir.ObserveControlReads)
	if err != nil || !found || fault.barriers != 0 {
		t.Fatalf("report inspection = %t, %v after %d barriers; want the closed operation and no barrier", found, err, fault.barriers)
	}
	found, err = inspect(taskdir.ProveControlReads)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || found || fault.barriers == 0 {
		t.Fatalf("acting inspection over failing journal barriers = %t, %v after %d barriers; want uncertain durability and no operation", found, err, fault.barriers)
	}
	store.SetFaultInjector(nil)
	found, err = inspect(taskdir.ProveControlReads)
	// The proven operation is this row's owner, so the row is claimed and
	// refused instead of being offered to another journal family.
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !found {
		t.Fatalf("acting inspection over an unproven generation = %t, %v; want its row refused with uncertain durability", found, err)
	}
	restore()
	if found, err = inspect(taskdir.ProveControlReads); err != nil || !found {
		t.Fatalf("acting inspection after the proofs recovered = %t, %v", found, err)
	}
}

// refuseInspectionBarriers counts every barrier of its store and fails only
// those of one inspection journal.
type refuseInspectionBarriers struct {
	faultfixture.BaseFaultInjector
	journal  string
	armed    bool
	barriers int
}

func (f *refuseInspectionBarriers) barrier(path string) error {
	f.barriers++
	if f.armed && (path == f.journal || strings.HasPrefix(path, f.journal+string(filepath.Separator))) {
		return errors.New("injected inspection barrier failure")
	}
	return nil
}

func (f *refuseInspectionBarriers) OnDirBarrier(path string) error { return f.barrier(path) }

func (f *refuseInspectionBarriers) OnParentDirBarrier(path string) error { return f.barrier(path) }

func (f *refuseInspectionBarriers) OnPostLinkDirBarrier(path string) error { return f.barrier(path) }

func (f *refuseInspectionBarriers) OnLockFileBarrier(path string) error { return f.barrier(path) }

func (f *refuseInspectionBarriers) OnLockParentDirBarrier(path string) error {
	return f.barrier(path)
}
func (f *refuseInspectionBarriers) OnFlock(string, int) error { return nil }

// A workspace operation whose ID also names an inspection journal belongs to
// neither family. The report finds that collision through a report handle,
// with no barrier; the acting inspection proves the colliding journal, so
// failing only that journal's proof refuses with uncertain durability, and a
// retry after the proof recovers reports the proven collision.
func TestInspectPrivateOperationReportsAnInspectionCollisionWithoutProvingIt(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	request := operation.Request()
	if err := operation.RecordReceipt(t.Context(), 9); err != nil {
		t.Fatal(err)
	}
	inspectionRequest := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := strings.Repeat("a", 64)
	binding := inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		RunnerOwnership: taskmeta.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
		Supervisor: request.Supervisor,
	}
	colliding, err := inspectionop.OpenOperationWithIdentityContext(t.Context(), store, inspectionRequest, binding, request.OperationID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = colliding.Close(); err != nil {
		t.Fatal(err)
	}
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.OperationID, QueueGroup: "default"}
	label := identity.Label()
	job := queuestatus.Job{ID: 9, Label: &label, State: queueprotocol.StateEnded, Group: identity.Group()}
	group := grouprecord.GroupRequestRecord{RootID: store.RootID, Supervisor: request.Supervisor, Name: (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(), ParallelTasks: 1}
	inspect := func(reading taskdir.ControlReading) (bool, error) {
		return InspectPrivateOperation(t.Context(), store, group, request.OperationID, job, reading)
	}

	fault := &refuseInspectionBarriers{journal: filepath.Join(store.Root, "inspections", request.OperationID), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	found, err := inspect(taskdir.ObserveControlReads)
	if !found || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) || fault.barriers != 0 {
		t.Fatalf("report inspection of a colliding ID = %t, %v after %d barriers; want the collision and no barrier", found, err, fault.barriers)
	}
	for attempt := range 2 {
		found, err = inspect(taskdir.ProveControlReads)
		if !found || !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("acting inspection %d with the colliding journal unproven = %t, %v; want uncertain durability", attempt, found, err)
		}
	}
	fault.armed = false
	found, err = inspect(taskdir.ProveControlReads)
	if !found || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("acting inspection after the proof recovered = %t, %v; want the proven collision", found, err)
	}
}
