package retirement

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remotecapture "github.com/hishamkaram/delegation-layer/internal/remote/payload/capture"
	remotedownload "github.com/hishamkaram/delegation-layer/internal/remote/payload/download"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement/eligibility"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteusage "github.com/hishamkaram/delegation-layer/internal/remote/payload/usage"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
)

func TestRemoteOriginPreviewPreservesSnapshotAndUploadLease(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	reader := taskfixture.Reader(t, store)
	usage, err := remoteusage.Usage(ctx, reader, id, remotedata.Origin)
	if err != nil {
		t.Fatal(err)
	}
	if usage.LayoutVersion != 2 || len(usage.Families) != 1 || usage.Families[0].Bytes < 12 {
		t.Fatalf("usage=%+v", usage)
	}
	preview, err := PreviewRetirement(ctx, reader, id, remotedata.Origin)
	if err != nil || !preview.Retirable || preview.Applied {
		t.Fatalf("preview=%+v %v", preview, err)
	}
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, id)
	if err != nil {
		t.Fatal("preview removed bytes", err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	lease, err := store.AcquireRemoteByteUse(ctx, id, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Retire(ctx, store, id, remotedata.Origin, true); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("retire during upload=%v", err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteOriginRetirementIsExplicitIdempotentAndKeepsHistory(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	reader := taskfixture.Reader(t, store)
	report, err := Retire(ctx, store, id, remotedata.Origin, true)
	if err != nil || !report.Applied {
		t.Fatalf("apply=%+v %v", report, err)
	}
	again, err := Retire(ctx, store, id, remotedata.Origin, true)
	if err != nil || !again.AlreadyDone {
		t.Fatalf("repeat=%+v %v", again, err)
	}
	if _, _, err = remotesnapshot.LoadSnapshot(ctx, store, id); !errors.Is(err, taskdir.ErrRemoteDataRetired) {
		t.Fatalf("retired snapshot loaded %v", err)
	}
	usage, err := remoteusage.Usage(ctx, reader, id, remotedata.Origin)
	if err != nil || !usage.Retired || usage.Families[0].Availability != "retired" {
		t.Fatalf("retired usage=%+v %v", usage, err)
	}
	reference, err := remote.OpenReference(ctx, store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reference.Intent(ctx); err != nil {
		t.Fatal("history removed", err)
	}
	if err = reference.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteOriginRetirementBlocksUncreatedCrossRootConsumer(t *testing.T) {
	ctx := transferbudget.Context(t)
	owner, id := transferfixture.SentOrigin(t)
	consumer, _, original := lifecyclefixture.NewAppTestTask(t, false)
	req := *original
	req.TaskID = strings.Repeat("b", 32)
	path, err := remotedata.Path(2, owner.Root, owner.RootID, id, remotedata.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	req.CanonicalCwd = filepath.Join(path, "workspace")
	use, err := consumer.BeginRemoteDataUse(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = use.Register(ctx); err != nil {
		t.Fatal(err)
	}
	if err = use.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := Retire(ctx, owner, id, remotedata.Origin, true)
	if !errors.Is(err, eligibility.ErrRetirementBlocked) || report.Applied || len(report.Blockers) != 1 {
		t.Fatalf("unknown consumer=%+v %v", report, err)
	}
	_, snapshot, err := remotesnapshot.LoadSnapshot(ctx, owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteDestinationRetirementKeepsWorkspaceAndReceipts(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("d", 32)
	req.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), OutputPaths: []string{"result.txt"}}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := store.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = os.WriteFile(filepath.Join(req.CanonicalCwd, "result.txt"), []byte("selected result"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.Complete(t, td)
	if report, e := Retire(ctx, store, req.TaskID, remotedata.Destination, true); !errors.Is(e, eligibility.ErrRetirementBlocked) || !reflect.DeepEqual(report.Blockers, []string{"capture_pending"}) {
		t.Fatalf("uncaptured output=%+v %v", report, e)
	}
	receipt, err := remotecapture.CaptureOutputs(ctx, store, td)
	if err != nil {
		t.Fatal(err)
	}
	if report, e := Retire(ctx, store, req.TaskID, remotedata.Destination, true); e != nil || !report.Applied {
		t.Fatalf("retire destination=%+v %v", report, e)
	}
	if data, e := os.ReadFile(filepath.Join(req.CanonicalCwd, "result.txt")); e != nil || string(data) != "selected result" {
		t.Fatalf("prepared cwd removed: %q %v", data, e)
	}
	assertRetirementFamiliesRemoved(t, store, req.TaskID)
	repeated, err := remotecapture.CaptureOutputs(ctx, store, td)
	if err != nil || !reflect.DeepEqual(receipt, repeated) {
		t.Fatalf("retired capture changed: %+v %v", repeated, err)
	}
	assertRetiredOutputDownload(t, store, &req)
}

func TestRemoteDestinationRetirementBlocksLegacyInputConsumers(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("e", 32)
	req.Remote = &taskremote.RemoteBinding{OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), InputSHA256: strings.Repeat("d", 64)}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := store.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})
	taskfixture.Complete(t, td)
	report, err := Retire(ctx, store, req.TaskID, remotedata.Destination, true)
	if !errors.Is(err, eligibility.ErrRetirementBlocked) || !reflect.DeepEqual(report.Blockers, []string{"legacy_inputs_consumers_unknown"}) {
		t.Fatalf("legacy consumer=%+v %v", report, err)
	}
}

type retirementInterruption struct {
	faultfixture.BaseFaultInjector
	target  string
	failure error
	fired   bool
}

func (f *retirementInterruption) OnAfterLinkDirBarrier(path string) error {
	if path == f.target && !f.fired {
		f.fired = true
		return f.failure
	}
	return nil
}

func TestRemoteOriginRetirementResumesAfterDurableTombstone(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	injected := errors.New("interruption after tombstone publication")
	hook := &retirementInterruption{target: filepath.Join(store.Root, "remote-refs", id, "retirement.json"), failure: injected}
	store.SetFaultInjector(hook)
	if report, err := Retire(ctx, store, id, remotedata.Origin, true); !hook.fired || !errors.Is(err, injected) || report.Applied {
		t.Fatalf("interruption=%+v %v fired=%v", report, err, hook.fired)
	}
	store.SetFaultInjector(nil)
	reader := taskfixture.Reader(t, store)
	before, present, err := remotetombstone.ReadRetirement(ctx, reader, id, remotedata.Origin)
	if err != nil || !present {
		t.Fatalf("tombstone missing: %+v %v", before, err)
	}
	if _, _, err = remotesnapshot.LoadSnapshot(ctx, store, id); !errors.Is(err, taskdir.ErrRemoteDataRetired) {
		t.Fatalf("interrupted retirement admitted new use: %v", err)
	}
	if report, e := Retire(ctx, store, id, remotedata.Origin, true); e != nil || !report.Applied || report.AlreadyDone {
		t.Fatalf("resume=%+v %v", report, e)
	}
	after, present, err := remotetombstone.ReadRetirement(ctx, reader, id, remotedata.Origin)
	if err != nil || !present || !reflect.DeepEqual(before, after) {
		t.Fatalf("tombstone changed: before=%+v after=%+v %v", before, after, err)
	}
}

func TestRemoteOriginRetirementWaitsForCanonicalConsumerClosure(t *testing.T) {
	ctx := transferbudget.Context(t)
	owner, id := transferfixture.SentOrigin(t)
	consumer, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("b", 32)
	path, err := remotedata.Path(2, owner.Root, owner.RootID, id, remotedata.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	req.CanonicalCwd = filepath.Join(path, "workspace")
	use, err := consumer.BeginRemoteDataUse(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := use.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = use.Register(ctx); err != nil {
		t.Fatal(err)
	}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := consumer.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})
	if err = use.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := Retire(ctx, owner, id, remotedata.Origin, true)
	if !errors.Is(err, eligibility.ErrRetirementBlocked) || len(report.Blockers) != 1 {
		t.Fatalf("live consumer=%+v %v", report, err)
	}
	taskfixture.Complete(t, td)
	report, err = Retire(ctx, owner, id, remotedata.Origin, true)
	if err != nil || !report.Applied {
		t.Fatalf("closed consumer=%+v %v", report, err)
	}
}

func assertRetirementFamiliesRemoved(t *testing.T, store *taskdir.Store, id string) {
	t.Helper()
	for _, family := range []remotedata.Family{remotedata.Inputs, remotedata.Outputs} {
		root, err := remotedata.Open(2, store.Root, store.RootID, id, family, false)
		if root != nil {
			if e := root.Close(); e != nil {
				t.Error(e)
			}
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("owned family remains: %s %v", family, err)
		}
	}
}

func assertRetiredOutputDownload(t *testing.T, store *taskdir.Store, req *taskspec.TaskRecord) {
	t.Helper()
	ctx := transferbudget.Context(t)
	reader := taskfixture.Reader(t, store)
	response := remotedownload.Download(ctx, reader, remoteprotocol.Request{Operation: remoteprotocol.Download, Root: store.Root, TaskID: req.TaskID, IntentSHA256: req.Remote.IntentSHA256, Expected: &remoteprotocol.Identity{RootID: store.RootID}, Transfer: &remoteprotocol.TransferRequest{Selector: "output:result.txt"}}, remoteprotocol.Response{})
	if response.Failure != nil || response.Transfer == nil || response.Transfer.Availability != "retired" {
		t.Fatalf("retired download=%+v", response)
	}
}

func TestOperatorDispositionDoesNotAuthorizeRemotePayloadRetirement(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	requireDispositionRetirementTest(t, err)
	request := *original
	request.TaskID = strings.Repeat("f", 32)
	request.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), OutputPaths: []string{"result.txt"}}
	meta.TaskID = request.TaskID
	meta.SpecSHA256 = ""
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	requireDispositionRetirementTest(t, err)
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	boot, err := bootid.Current()
	requireDispositionRetirementTest(t, err)
	self, err := processwatch.ObserveProcess(os.Getpid())
	requireDispositionRetirementTest(t, err)
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	requireDispositionRetirementTest(t, err)
	t.Cleanup(func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	deadline := time.Now().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "retire-settlement", BootID: boot, Deadline: deadline})
	requireDispositionRetirementTest(t, err)
	_, err = td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "retire-settlement", BootID: boot, Deadline: deadline})
	requireDispositionRetirementTest(t, err)
	_, err = td.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	requireDispositionRetirementTest(t, err)
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	receipt, err := td.ReadSupervisorReceipt()
	requireDispositionRetirementTest(t, err)
	queue := taskdisposition.OperatorDispositionQueue{NumericTaskID: receipt.NumericTaskID, Label: receipt.Label, Ended: true}
	_, challenge, err := td.PrepareOperatorDispositionContext(ctx, queue, processwatch.NativeObservation{})
	requireDispositionRetirementTest(t, err)
	_, err = td.ConfirmOperatorDispositionContext(ctx, queue, challenge, processwatch.NativeObservation{})
	requireDispositionRetirementTest(t, err)
	report, err := Retire(ctx, store, td.TaskID, remotedata.Destination, true)
	if !errors.Is(err, eligibility.ErrRetirementBlocked) || report.Applied {
		t.Fatalf("maintenance permission retired payloads: %+v %v", report, err)
	}
	if _, err = os.Stat(filepath.Join(td.Dir, "operator-disposition.json")); err != nil {
		t.Fatal(err)
	}
}

func requireDispositionRetirementTest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
