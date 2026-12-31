package rebootjournal

import (
	"context"
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Stage names the durable native-lifetime evidence a predecessor
// carries when its machine rebooted during the provider turn.
type Stage int

const (
	// None records no lifetime journal at all.
	None Stage = iota
	// Open records intent, registration, and worker only.
	Open
	// ClosedPreviousBoot adds the previous-boot empty-scope
	// termination and the previous-boot worker absence disposition.
	ClosedPreviousBoot
	// ClosedBudget closes the registered scope natively: the
	// guardian recorded a budget empty-scope termination, then the worker's
	// native Wait exited with an error.
	ClosedBudget
	// Closed by the opt-in provider output-silence deadline.
	ClosedSilence
	// ClosedRequested is the same native closure after a user
	// stop won the recorded termination cause.
	ClosedRequested
	// ClosedRecovery is the same native closure after the runner ended a
	// provider that could not finish starting.
	ClosedRecovery
	// ClosedUnboundWorker is a cooperative scope whose started
	// worker's identity was never recorded: the live guardian recorded the
	// worker's exact Wait without a worker binding, then a recovery
	// empty-scope termination with no launches.
	ClosedUnboundWorker
)

const (
	rebootPreviousBootID = "reboot-previous-boot"
	rebootCurrentBootID  = "reboot-current-boot"
	rebootWorkerPID      = 4242
)

func Record(t *testing.T, td *taskdir.TaskDir, stage Stage) {
	t.Helper()
	if stage == None {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := time.Now().UTC().Add(time.Hour)
	if stage == ClosedUnboundWorker {
		recordUnboundWorkerLifetimeClosure(ctx, t, td, deadline)
		return
	}
	if _, err = td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopePlan: "reboot-plan", BootID: rebootPreviousBootID, Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopeID: "reboot-scope", BootID: rebootPreviousBootID, Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{PID: rebootWorkerPID, ProcessStart: "reboot-worker-start", BootID: rebootPreviousBootID}); err != nil {
		t.Fatal(err)
	}
	recordExactRebootClosure(ctx, t, td, stage)
}

// recordExactRebootClosure adds the stage's closing records to an exact-scope
// lifetime whose worker is already recorded.
func recordExactRebootClosure(ctx context.Context, t *testing.T, td *taskdir.TaskDir, stage Stage) {
	t.Helper()
	switch stage {
	case Open:
		// An open lifetime keeps only intent, registration, and worker.
	case None, ClosedUnboundWorker:
		t.Fatalf("lifetime stage %d records no exact-scope worker", stage)
	case ClosedPreviousBoot:
		if _, err := td.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationPreviousBoot); err != nil {
			t.Fatal(err)
		}
		if _, err := td.RecordLifetimeWorkerAbsenceContext(ctx, lifetimerecord.LifetimeAbsencePreviousBoot, rebootCurrentBootID); err != nil {
			t.Fatal(err)
		}
	case ClosedBudget:
		recordNativeLifetimeClosure(ctx, t, td, lifetimerecord.LifetimeTerminationBudget)
	case ClosedSilence:
		recordNativeLifetimeClosure(ctx, t, td, silencepolicy.StopCauseOutputSilence)
	case ClosedRequested:
		recordNativeLifetimeClosure(ctx, t, td, lifetimerecord.LifetimeTerminationRequested)
	case ClosedRecovery:
		recordNativeLifetimeClosure(ctx, t, td, lifetimerecord.LifetimeTerminationRecovery)
	}
}

// recordUnboundWorkerLifetimeClosure records the durable facts a live guardian
// leaves when the started worker's process identity could not be observed.
func recordUnboundWorkerLifetimeClosure(ctx context.Context, t *testing.T, td *taskdir.TaskDir, deadline time.Time) {
	t.Helper()
	if _, err := td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "reboot-plan", BootID: rebootPreviousBootID, Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "reboot-scope", BootID: rebootPreviousBootID, Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	wait := lifetimefacts.LifetimeWorkerWaitFacts{ChildPID: rebootWorkerPID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode}
	if _, err := td.RecordLifetimeWorkerWaitContext(ctx, wait); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationRecovery); err != nil {
		t.Fatal(err)
	}
}

// recordNativeLifetimeClosure records the guardian's empty-scope termination
// with cause, then the worker's native Wait that exited with an error.
func recordNativeLifetimeClosure(ctx context.Context, t *testing.T, td *taskdir.TaskDir, cause string) {
	t.Helper()
	if _, err := td.RecordLifetimeTerminationContext(ctx, cause); err != nil {
		t.Fatal(err)
	}
	workerDigest, err := td.LifetimeWorkerDigestContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	wait := lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: workerDigest, ChildPID: rebootWorkerPID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode}
	if _, err = td.RecordLifetimeWorkerWaitContext(ctx, wait); err != nil {
		t.Fatal(err)
	}
}

// RequireClosed resolves the canonical closure from the loaded
// production records: previous-boot empty scope plus a non-native absence.
func RequireClosed(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatalf("canonical lifetime evidence did not load: %v", err)
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || !closure.Closed() || closure.Kind != lifetimeclosure.LifetimeClosureRegisteredRecovered {
		t.Fatalf("lifetime closure = %+v err=%v, want closed registered-recovered", closure, err)
	}
	if evidence.Termination == nil || evidence.Termination.Cause != lifetimerecord.LifetimeTerminationPreviousBoot || !evidence.Termination.ScopeEmpty {
		t.Fatalf("termination = %+v, want previous-boot with empty scope", evidence.Termination)
	}
	wait := evidence.WorkerWait
	if wait == nil || wait.Result != lifetimerecord.LifetimeWorkerWaitAbsent || wait.AbsenceProof != lifetimerecord.LifetimeAbsencePreviousBoot || wait.ExitCode != nil {
		t.Fatalf("worker completion = %+v, want previous-boot absence and no native Wait", wait)
	}
}
