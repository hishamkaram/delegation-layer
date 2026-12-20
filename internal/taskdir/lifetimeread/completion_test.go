package lifetimeread_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

type completionTestStore interface {
	lifetimeread.Reader
	AcquireLifetimeOwner(context.Context) (*taskdir.LifetimeOwnerLease, error)
	RecordLifetimeIntentContext(context.Context, lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
	RecordLifetimeRegistrationContext(context.Context, lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
	RecordLifetimeWorkerContext(context.Context, lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error)
	RecordLifetimeWorkerWaitContext(context.Context, lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
	RecordLifetimeTerminationContext(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error)
	RecordLifetimeWorkerAbsenceContext(context.Context, lifetimerecord.LifetimeAbsenceProof, string) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
}

type completionFixture struct {
	store    *taskdir.Store
	records  completionTestStore
	waitPath string
	deadline time.Time
}

func newCompletionTestStore(t *testing.T, family string) completionFixture {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	if family == "task" {
		td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
		return completionFixture{store: store, records: td, waitPath: filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)}
	}
	id := strings.Repeat("a", 32)
	ownerKind := lifetimerecord.LifetimeOwnerInspection
	var control *taskdir.ControlDir
	directory := "inspections"
	var err error
	if family == "workspace" {
		ownerKind = lifetimerecord.LifetimeOwnerWorkspace
		directory = workspacepath.OperationsDirectory
		control, err = store.OpenWorkspaceOperation(t.Context(), id, true)
	} else {
		control, err = store.OpenInspection(id, true)
	}
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	digest := taskdigest.ComputeSHA256([]byte("completion-test"))
	deadline := time.Now().UTC().Add(time.Hour)
	records, err := taskdir.NewControlLifetime(control, store.RootID, id, ownerKind, digest, deadline)
	testassert.Must(t, err)
	return completionFixture{store: store, records: records, waitPath: filepath.Join(store.Root, directory, id, controlpath.WorkerWaitName), deadline: deadline}
}

func TestLifetimeEvidenceUnregisteredRecoveryFencesLateRegistration(t *testing.T) {
	for _, family := range []string{"task", "inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			fixture := newCompletionTestStore(t, family)
			records := fixture.records
			owner, err := ownerlease.Acquire(t.Context(), t, records.AcquireLifetimeOwner)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, owner.Release()) })
			facts := lifetimefixture.PrepareIntent(t, records, fixture.deadline)
			completion, err := records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
			testassert.Must(t, err)
			if completion.RegistrationSHA256 != "" || completion.IntentSHA256 == "" || completion.ExitCode != nil {
				t.Fatalf("fabricated native facts: %+v", completion)
			}
			evidence, err := lifetimeread.LoadEvidence(t.Context(), records)
			testassert.Must(t, err)
			closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
			testassert.Must(t, err)
			if closure.Kind != lifetimeclosure.LifetimeClosureUnregisteredRecovered {
				t.Fatalf("closure = %+v", closure)
			}
			if _, err = records.RecordLifetimeRegistrationContext(t.Context(), facts); !errors.Is(err, task.ErrTerminalTask) {
				t.Fatalf("late registration = %v, want terminal refusal", err)
			}
			again, err := records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
			testassert.Must(t, err)
			if *again != *completion {
				t.Fatal("recovery retry changed the completion winner")
			}
		})
	}
}

func TestLifetimeEvidenceRecoveredCompletionCannotBeReplacedByNativeWait(t *testing.T) {
	for _, family := range []string{"task", "inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			fixture := newCompletionTestStore(t, family)
			records, path := fixture.records, fixture.waitPath
			owner, err := ownerlease.Acquire(t.Context(), t, records.AcquireLifetimeOwner)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, owner.Release()) })
			facts := lifetimefixture.PrepareIntent(t, records, fixture.deadline)
			_, err = records.RecordLifetimeRegistrationContext(t.Context(), facts)
			testassert.Must(t, err)
			worker, err := records.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "completion-start", BootID: facts.BootID})
			testassert.Must(t, err)
			termination, err := records.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
			testassert.Must(t, err)
			completion, err := records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceExactWorker, facts.BootID)
			testassert.Must(t, err)
			before, err := os.ReadFile(path)
			testassert.Must(t, err)
			workerData, err := controlrecord.MarshalCanonical(worker)
			testassert.Must(t, err)
			exitCode := 0
			_, err = records.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(workerData), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode})
			if err == nil {
				t.Fatal("native Wait overwrote recovered completion")
			}
			after, err := os.ReadFile(path)
			testassert.Must(t, err)
			if string(before) != string(after) {
				t.Fatal("completion bytes changed after conflicting writer")
			}
			evidence, err := lifetimeread.LoadEvidence(t.Context(), records)
			testassert.Must(t, err)
			closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
			testassert.Must(t, err)
			if closure.Kind != lifetimeclosure.LifetimeClosureRegisteredRecovered || *evidence.Termination != *termination || *evidence.WorkerWait != *completion {
				t.Fatalf("recovery changed native authority: %+v", closure)
			}
		})
	}
}

func TestLifetimeEvidenceAmbiguousAbsenceWriteReturnsMatchingWinner(t *testing.T) {
	for _, family := range []string{"task", "inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			fixture := newCompletionTestStore(t, family)
			records, path := fixture.records, fixture.waitPath
			owner, err := ownerlease.Acquire(t.Context(), t, records.AcquireLifetimeOwner)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, owner.Release()) })
			facts := lifetimefixture.PrepareIntent(t, records, fixture.deadline)
			injected := errors.New("completion publication acknowledgement failed")
			fault := &prooffixture.AfterLink{Target: path, Injected: injected}
			switch records.(type) {
			case *taskdir.TaskDir, *taskdir.ControlLifetime:
			default:
				t.Fatal("completion fixture did not use a production record store")
			}
			fixture.store.SetFaultInjector(fault)
			t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
			completion, err := records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
			if !errors.Is(err, injected) || completion == nil {
				t.Fatalf("matching published winner was not classified: completion=%+v err=%v", completion, err)
			}
			evidence, err := lifetimeread.LoadEvidence(t.Context(), records)
			testassert.Must(t, err)
			closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
			testassert.Must(t, err)
			if !closure.Closed() || evidence.WorkerWait == nil || *evidence.WorkerWait != *completion {
				t.Fatal("ambiguous acknowledgement lost or changed durable closure")
			}
		})
	}
}

// A matching worker Wait winner left by a failed publication barrier is not
// returned until its proof succeeds; a retry repeats that proof.
func TestLifetimeWorkerWaitReturnsNoUnprovenMatchingWinner(t *testing.T) {
	for _, family := range []string{"task", "inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			fixture := newCompletionTestStore(t, family)
			records, path := fixture.records, fixture.waitPath
			owner, err := ownerlease.Acquire(t.Context(), t, records.AcquireLifetimeOwner)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, owner.Release()) })
			facts := lifetimefixture.PrepareIntent(t, records, fixture.deadline)
			record := func() (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
				return records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
			}
			setFault := fixture.store.SetFaultInjector
			setFault(prooffixture.Fail([]string{path}, nil))
			if winner, recordErr := record(); winner != nil || !errors.Is(recordErr, prooferr.ErrUncertainDurability) {
				t.Fatalf("failed publication proof = %+v, %v", winner, recordErr)
			}
			setFault(prooffixture.Fail([]string{path}, []string{filepath.Dir(path)}))
			if winner, recordErr := record(); winner != nil || !errors.Is(recordErr, prooferr.ErrUncertainDurability) {
				t.Fatalf("retry over a failing proof = %+v, %v", winner, recordErr)
			}
			setFault(nil)
			winner, err := record()
			testassert.Must(t, err)
			again, err := record()
			testassert.Must(t, err)
			if winner == nil || !reflect.DeepEqual(winner, again) {
				t.Fatalf("proven winner = %+v, replay %+v", winner, again)
			}
		})
	}
}
