package lifetimeread_test

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// The hook runs after a validated leaf read, outside the store's transaction.
// It deterministically interleaves the real publisher with evidence assembly.
type interleavedLifetimeReader struct {
	lifetimeread.Reader
	boundary string
	publish  func()
}

func (r *interleavedLifetimeReader) after(boundary string) {
	if r.boundary == boundary && r.publish != nil {
		publish := r.publish
		r.publish = nil
		publish()
	}
}

func (r *interleavedLifetimeReader) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	record, err := r.Reader.ReadLifetimeRegistrationContext(ctx)
	r.after("registration")
	return record, err
}

func (r *interleavedLifetimeReader) ReadLifetimeWorkerContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	record, err := r.Reader.ReadLifetimeWorkerContext(ctx)
	r.after("worker")
	return record, err
}

func (r *interleavedLifetimeReader) ReadLifetimeLaunchesContext(ctx context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	records, err := r.Reader.ReadLifetimeLaunchesContext(ctx)
	r.after("launches")
	return records, err
}

func (r *interleavedLifetimeReader) ReadLifetimeTerminationContext(ctx context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	record, err := r.Reader.ReadLifetimeTerminationContext(ctx)
	r.after("termination")
	return record, err
}

type interleavingTestStore interface {
	completionTestStore
	RecordLifetimeLaunchContext(context.Context, lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error)
}

func publishInterleavingWorker(t *testing.T, records completionTestStore, bootID string) {
	t.Helper()
	_, err := records.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "interleaved-worker", BootID: bootID})
	testassert.Must(t, err)
}

func publishInterleavingWait(t *testing.T, records completionTestStore) {
	t.Helper()
	worker, err := records.ReadLifetimeWorkerContext(t.Context())
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(worker)
	testassert.Must(t, err)
	exitCode := 0
	_, err = records.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode})
	testassert.Must(t, err)
}

func publishInterleavingLaunch(t *testing.T, records interleavingTestStore, sequence uint64) {
	t.Helper()
	_, err := records.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: sequence, PID: 2345, ProcessStart: "interleaved-launch", PGID: 2345})
	testassert.Must(t, err)
}

func prepareInterleaving(t *testing.T, records interleavingTestStore, boundary string, deadline time.Time) (func(), lifetimeclosure.LifetimeClosureKind) {
	t.Helper()
	facts := lifetimefixture.PrepareIntent(t, records, deadline)
	if boundary != "registration" {
		_, err := records.RecordLifetimeRegistrationContext(t.Context(), facts)
		testassert.Must(t, err)
	}
	if boundary == "launches" || boundary == "termination" {
		publishInterleavingWorker(t, records, facts.BootID)
	}
	if boundary == "launches" {
		publishInterleavingLaunch(t, records, 1)
	}
	return func() {
		publishInterleavingCompletion(t, records, facts, boundary)
	}, interleavingClosure(boundary)
}

func interleavingClosure(boundary string) lifetimeclosure.LifetimeClosureKind {
	if boundary == "termination" {
		return lifetimeclosure.LifetimeClosureRegisteredRecovered
	}
	return lifetimeclosure.LifetimeClosureRegisteredNative
}

func publishInterleavingCompletion(t *testing.T, records interleavingTestStore, facts lifetimefacts.LifetimeRegistrationFacts, boundary string) {
	t.Helper()
	if boundary == "registration" {
		_, err := records.RecordLifetimeRegistrationContext(t.Context(), facts)
		testassert.Must(t, err)
	}
	if boundary == "registration" || boundary == "worker" {
		publishInterleavingWorker(t, records, facts.BootID)
	}
	if boundary == "launches" {
		publishInterleavingLaunch(t, records, 2)
	}
	_, err := records.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
	testassert.Must(t, err)
	if boundary == "termination" {
		_, err = records.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceExactWorker, facts.BootID)
		testassert.Must(t, err)
		return
	}
	publishInterleavingWait(t, records)
}

func TestLifetimeEvidenceConcurrentPublicationKeepsDependencies(t *testing.T) {
	for _, family := range []string{"task", "inspection", "workspace"} {
		for _, boundary := range []string{"registration", "worker", "launches", "termination"} {
			t.Run(family+"/"+boundary, func(t *testing.T) {
				fixture := newCompletionTestStore(t, family)
				records := fixture.records
				writer, ok := records.(interleavingTestStore)
				if !ok {
					t.Fatal("production fixture cannot publish launches")
				}
				owner, err := ownerlease.Acquire(t.Context(), t, writer.AcquireLifetimeOwner)
				testassert.Must(t, err)
				t.Cleanup(func() { testassert.Must(t, owner.Release()) })
				publish, wantClosure := prepareInterleaving(t, writer, boundary, fixture.deadline)
				reader := &interleavedLifetimeReader{Reader: records, boundary: boundary, publish: publish}
				evidence, err := lifetimeread.LoadEvidence(t.Context(), reader)
				testassert.Must(t, err)
				closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
				testassert.Must(t, err)
				if closure.Closed() || reader.publish != nil {
					t.Fatalf("interleaved read must be a conservative open prefix: %+v", closure)
				}
				evidence, err = lifetimeread.LoadEvidence(t.Context(), records)
				testassert.Must(t, err)
				closure, err = lifetimeclosure.ResolveLifetimeClosure(evidence)
				testassert.Must(t, err)
				if closure.Kind != wantClosure {
					t.Fatalf("quiescent closure = %q, want %q", closure.Kind, wantClosure)
				}
			})
		}
	}
}
