package retiredcase

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteretirement "github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// New saves an intent at an origin and creates its bound
// destination task, completed, closed and retired.
func New(t *testing.T) (*taskdir.Store, *taskdir.Store, *remote.Reference, remoteprotocol.Request) {
	t.Helper()
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("d", 32)
	brief := []byte("brief")
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: origin.RootID, TaskID: id, Device: "worker", Executable: "delegate", Destination: remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: destination.Root, RootID: destination.RootID}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, RemoteCwd: original.CanonicalCwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}, StorageLayout: taskremote.RemoteDataOrganized}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = id
	req.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: origin.RootID, IntentSHA256: digest}
	meta.TaskID, meta.SpecSHA256 = id, ""
	td, err := destination.CreateTask(id, &req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	closeRetiredFixtureTask(t, td)
	if report, retireErr := remoteretirement.Retire(ctx, destination, id, remotedata.Destination, true); retireErr != nil || !report.Applied {
		t.Fatalf("retire destination fixture = %+v, %v", report, retireErr)
	}
	reference, err := remote.OpenReference(ctx, origin, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = reference.SaveIntent(ctx, intent, brief); err != nil {
		t.Fatal(err)
	}
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Reconcile, IntentSHA256: digest, Expected: &intent.Destination, Root: destination.Root, TaskID: id, Intent: &intent, Data: brief}
	return origin, destination, reference, request
}

// closeRetiredFixtureTask runs the task to a collected outcome and records
// its worker's disposal, which closes its lifetime.
func closeRetiredFixtureTask(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	ctx := transferbudget.Context(t)
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	for _, step := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, func() error { return td.WriteRawFiles("answer\n", "") }} {
		if err = step(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "retired-admission-fixture", BootID: "retired-admission-boot", Deadline: time.Now().Add(time.Minute).UTC()}
	if _, err = td.RecordLifetimeIntentContext(ctx, facts); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerAbsenceContext(ctx, lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID); err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	if outcome, cleanup, collectErr := td.Collect(predicateref.FixturePredicateRef()); collectErr != nil || cleanup != nil || outcome == nil {
		t.Fatalf("fixture did not finish: outcome=%+v error=%v", outcome, errors.Join(collectErr, cleanup))
	}
}
