package taskstatus

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestScheduledUnlaunchedProofRetainsSubmittedCancellationReference(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	prepareScheduledNeverStartedSubmission(t, td)
	id := "dddddddddddddddddddddddddddddddd"
	permit, err := td.PrepareStop(id, "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	// Fence deliberately excludes submission. The nonfencing wrapper uses
	// the existing permanent refusal without relaxing the fence's policy.
	fenced, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	if err != nil || fenced {
		t.Fatalf("submitted task unexpectedly eligible for abandonment: %v %v", fenced, err)
	}
	proven, ref, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	if err != nil || !proven {
		t.Fatalf("existing submitted refusal not proven: %v %q %v", proven, ref, err)
	}
	record, err := td.ReadStopRequest(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil || taskdigest.ComputeSHA256(data) != ref {
		t.Fatalf("proof reference differs from validated refusal: %q %v", ref, err)
	}
	if _, err = guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("proof fabricated native closure: %v", err)
	}
	// Neither a permanent refusal alone nor a negative queue reply proves
	// that the submitted row was removed by this cancellation.
	assertScheduledFenceCollectionHasNoTerminalFacts(t, store.Root, td)
	if err = td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "remove", Acknowledged: false}); err != nil {
		t.Fatal(err)
	}
	assertScheduledFenceCollectionHasNoTerminalFacts(t, store.Root, td)
}

func prepareScheduledNeverStartedSubmission(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	receipt, err := (queueobservation.Observation{
		Matched: true, NumericTaskID: 7, Binding: meta.SupervisorConfig,
		Identity: queueidentity.TaskIdentity(req, meta, spec, metaHash, nil),
	}).Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
}

func TestScheduledFenceReadersPreserveAutomaticCauseWithoutTerminalFacts(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	prepareScheduledSubmissionFailure(t, td)
	// This is an ordinary post-creation submission failure, without any submit
	// intent or provider execution. Status first observes authoritative storage.
	before, err := Status(store, td, superroute.SupervisorOptions{}, "", provider.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if !before.AdmissionObserved || before.Admission != task.AdmissionNotAdmitted {
		t.Fatalf("pre-fence status: %+v", before)
	}
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	if err != nil || !proven || taskdigest.ValidateSHA256(digest) != nil {
		t.Fatalf("fence: %v %q %v", proven, digest, err)
	}
	status, err := Status(store, td, superroute.SupervisorOptions{}, "", provider.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if !status.StopsRead || len(status.Stops) != 1 || status.Stops[0].Request.Cause != stoprecord.StopCauseAutomaticAbandonment {
		t.Fatalf("status lost truthful automatic refusal: %+v", status)
	}
	if status.LivenessObserved || status.Continuation != nil || status.Inspection.Outcome != nil {
		t.Fatalf("status fabricated execution closure: %+v", status)
	}
	assertScheduledFenceCollectionHasNoTerminalFacts(t, store.Root, td)
}

func prepareScheduledSubmissionFailure(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	conflicting := meta.SupervisorConfig
	conflicting.ConfigDigest = taskdigest.ComputeSHA256([]byte("different supervisor configuration"))
	permit, err := td.PrepareSubmission(conflicting)
	if permit != nil {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Fatal(releaseErr)
		}
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("ordinary submission validation failure: %v", err)
	}
}

func assertScheduledFenceCollectionHasNoTerminalFacts(t *testing.T, root string, td *taskdir.TaskDir) {
	t.Helper()
	collected, err := collection.Collect(root, td, collection.CollectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if collected.Completion != nil || collected.Continuation != nil || !collected.Waiting {
		t.Fatalf("collection fabricated completion: %+v", collected)
	}
	if _, err = guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("admission refusal fabricated native closure proof: %v", err)
	}
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json", filepath.Join("lifetime", "terminated.json"), filepath.Join("lifetime", "worker-wait.json")} {
		if _, err = os.Lstat(filepath.Join(td.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("automatic refusal fabricated %s: %v", name, err)
		}
	}
}

func TestScheduledFenceGuardianReplayRefusesBeforeAnyNativeWork(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	if err != nil || !proven {
		t.Fatalf("fence: %v %v", proven, err)
	}
	server, client := net.Pipe()
	t.Cleanup(func() {
		if closeErr := errors.Join(server.Close(), client.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	scopeCalls, workerCalls := 0, 0
	owner, err := guardian.New(guardiansetup.Options{
		RootID: req.RootID, TaskID: req.TaskID, Deadline: time.Now().Add(time.Minute), Records: td,
		AcquireOwner:   func(ctx context.Context) (guardiansetup.Owner, error) { return td.AcquireLifetimeOwner(ctx) },
		ReconcileOwned: func(context.Context) error { return errors.New("refused replay must not recover native state") },
		Worker:         exec.Command("unused-refused-worker"), Connection: server,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			return nil, errors.New("refused replay must not create scope")
		},
		StartWorker: func(*exec.Cmd) error {
			workerCalls++
			return errors.New("refused replay must not start worker")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Run(t.Context()); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("guardian replay: %v", err)
	}
	if scopeCalls != 0 || workerCalls != 0 {
		t.Fatalf("automatic refusal launched native work: scopes=%d workers=%d", scopeCalls, workerCalls)
	}
}
