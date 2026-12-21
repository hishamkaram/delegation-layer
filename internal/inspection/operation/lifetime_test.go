package operation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func putInspectionLifetimeLaunch(t *testing.T, op *Operation, registrationDigest string, sequence uint64) {
	putInspectionLifetimeLaunchAt(t, op, registrationDigest, sequence, sequence)
}

func putInspectionLifetimeLaunchAt(t *testing.T, op *Operation, registrationDigest string, fileSequence, recordSequence uint64) {
	t.Helper()
	request := op.Request()
	record := lifetimerecord.LifetimeLaunchRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             request.RootID,
		TaskID:             request.TaskID,
		RegistrationSHA256: registrationDigest,
		Sequence:           recordSequence,
		PID:                1000 + int(recordSequence),
		ProcessStart:       fmt.Sprintf("inspection-start-%d", recordSequence),
		PGID:               1000 + int(recordSequence),
		StartedAt:          request.CreatedAt,
	}
	created, err := op.control.Put(controlpath.LaunchName(fileSequence), record)
	opfixture.Must(t, err)
	if !created {
		t.Fatalf("lifetime launch %d was not created", fileSequence)
	}
}

func TestInspectionFixtureReleasesFailedLifetimeAcquisition(t *testing.T) {
	store, op := opfixture.Open(t, OpenOperation, "")
	reject, unlock := errors.New("owner acquisition"), errors.New("maintenance unlock")
	var lease *taskdir.LifetimeOwnerLease
	t.Cleanup(func() { opfixture.Must(t, lease.Release()) })
	t.Run("failed acquisition", func(t *testing.T) {
		store.SetFaultInjector(&faultfixture.Acquisition{Reject: reject, Unlock: unlock})
		defer store.SetFaultInjector(nil)
		var err error
		lease, err = op.AcquireLifetimeOwner(t.Context())
		opfixture.OwnLifetime(t, lease)
		if !errors.Is(err, reject) || !errors.Is(err, unlock) || !lease.CleanupPending() {
			t.Fatalf("expected acquisition and rollback failures with pending cleanup: %v", err)
		}
	})
	if lease.CleanupPending() {
		t.Fatal("failed acquisition left a borrowed maintenance lock")
	}
	retry, err := op.TryAcquireLifetimeOwner(t.Context())
	opfixture.OwnLifetime(t, retry)
	opfixture.Must(t, err)
	opfixture.Must(t, retry.Release())
}

func TestInspectionLifetimeRecordsBindOwnerAndFenceTermination(t *testing.T) {
	_, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	registration := lifetimefixture.Register(t, op, facts)
	assertInspectionLifetimeRegistration(t, op, facts, registration)
	recordInspectionLifetimeLaunchesForTest(t, op)
	assertInspectionLifetimeTermination(t, op)
}

func TestInspectionPresentTerminationWithMissingRegistrationIsNotAbsent(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	recordInspectionLifetimeLaunchesForTest(t, op)
	_, err := op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationCompleted)
	opfixture.Must(t, err)
	registrationPath := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.RegistrationName)
	opfixture.Must(t, os.Remove(registrationPath))

	if _, err = op.ReadLifetimeTerminationContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("termination read error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

func TestInspectionLifetimeRegistrationPostLinkErrorRequiresExactReplay(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	_, err := op.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "inspection-scope-plan-post-link",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	})
	opfixture.Must(t, err)

	store.SetFaultInjector(&inspectionLifetimePostLinkFault{})
	if _, err = op.RecordLifetimeRegistration(facts); err == nil {
		t.Fatal("post-link registration fault was not reported")
	}
	store.SetFaultInjector(nil)
	winner, err := op.ReadLifetimeRegistration()
	opfixture.Must(t, err)
	replayed, err := op.RecordLifetimeRegistration(facts)
	opfixture.Must(t, err)
	if replayed.ScopeID != winner.ScopeID || replayed.CreatedAt != winner.CreatedAt {
		t.Fatalf("registration replay changed winner: first=%+v replay=%+v", winner, replayed)
	}
}

func TestInspectionLifetimeWorkerPostLinkErrorRequiresExactReplay(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	registration := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, registration)
	facts := lifetimefacts.LifetimeWorkerFacts{PID: 404, ProcessStart: "inspection-worker-post-link", BootID: registration.BootID}
	store.SetFaultInjector(&inspectionLifetimeWorkerPostLinkFault{})
	if _, err := op.RecordLifetimeWorker(facts); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("worker post-link error = %v, want uncertain durability", err)
	}
	winner, err := op.ReadLifetimeWorker()
	opfixture.Must(t, err)
	store.SetFaultInjector(nil)
	replayed, err := op.RecordLifetimeWorker(facts)
	opfixture.Must(t, err)
	if !reflect.DeepEqual(replayed, winner) {
		t.Fatalf("worker replay changed winner: first=%+v replay=%+v", winner, replayed)
	}
}

type inspectionLifetimePostLinkFault struct{ faultfixture.BaseFaultInjector }

func (*inspectionLifetimePostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == controlpath.RegistrationName {
		return errors.New("injected inspection lifetime post-link failure")
	}
	return nil
}

type inspectionLifetimeWorkerPostLinkFault struct{ faultfixture.BaseFaultInjector }

func (*inspectionLifetimeWorkerPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == controlpath.WorkerName {
		return errors.New("injected inspection lifetime worker post-link failure")
	}
	return nil
}

func assertInspectionLifetimeRegistration(t *testing.T, op *Operation, facts lifetimefacts.LifetimeRegistrationFacts, registration *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	if registration.OwnerKind != lifetimerecord.LifetimeOwnerInspection || registration.OwnerSHA256 != op.Digest() {
		t.Fatalf("registration owner = %q/%q, want inspection/%q", registration.OwnerKind, registration.OwnerSHA256, op.Digest())
	}
	request := op.Request()
	if registration.RootID != request.RootID || registration.TaskID != request.TaskID || registration.Deadline != request.Deadline {
		t.Fatalf("registration identity/deadline = %+v, want root=%q task=%q deadline=%q", registration, request.RootID, request.TaskID, request.Deadline)
	}

	if _, err := op.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopeID:   "different-scope",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting registration error = %v, want identity mismatch", err)
	}
}

func recordInspectionLifetimeLaunchesForTest(t *testing.T, op *Operation) {
	t.Helper()
	request := op.Request()
	launch, err := op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1001, ProcessStart: "inspection-start-1", PGID: 1001})
	opfixture.Must(t, err)
	if launch.RegistrationSHA256 == "" || launch.RootID != request.RootID || launch.TaskID != request.TaskID {
		t.Fatalf("launch binding = %+v", launch)
	}
	_, err = op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 2, PID: 1002, ProcessStart: "inspection-start-2", PGID: 1002})
	opfixture.Must(t, err)
	launches, err := op.ReadLifetimeLaunches()
	opfixture.Must(t, err)
	if len(launches) != 2 || launches[0].Sequence != 1 || launches[1].Sequence != 2 {
		t.Fatalf("launch set = %+v", launches)
	}
}

func assertInspectionLifetimeTermination(t *testing.T, op *Operation) {
	t.Helper()
	termination, err := op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
	opfixture.Must(t, err)
	if termination.LaunchCount != 2 || !termination.ScopeEmpty || termination.Cause != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("termination = %+v", termination)
	}
	replayed, err := op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
	opfixture.Must(t, err)
	if *replayed != *termination {
		t.Fatalf("idempotent termination changed winner: first=%+v replay=%+v", termination, replayed)
	}
	if _, err = op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationCompleted); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting termination error = %v, want identity mismatch", err)
	}
	if _, err = op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 3, PID: 1003, ProcessStart: "inspection-start-3", PGID: 1003}); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch after termination error = %v, want terminal task", err)
	}
	has, err := op.HasTerminatedLifetime(lifetimerecord.LifetimeTerminationBudget)
	opfixture.Must(t, err)
	if !has {
		t.Fatal("budget termination was not authoritative")
	}
	has, err = op.HasTerminatedLifetime(lifetimerecord.LifetimeTerminationCompleted)
	opfixture.Must(t, err)
	if has {
		t.Fatal("termination reported for a different cause")
	}
}

func TestInspectionLifetimeRegistrationReadBindsOwner(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))

	path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.RegistrationName)
	data, err := os.ReadFile(path)
	opfixture.Must(t, err)
	var record lifetimerecord.LifetimeRegistrationRecord
	opfixture.Must(t, controlrecord.DecodeStrict(data, &record))
	record.OwnerSHA256 = strings.Repeat("f", 64)
	data, err = controlrecord.MarshalCanonical(record)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = op.ReadLifetimeRegistration(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("owner mismatch read error = %v, want identity mismatch", err)
	}
}

func TestInspectionLifetimeReadsRequireCanonicalWinners(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))

	path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.RegistrationName)
	data, err := os.ReadFile(path)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, append(data, ' '), 0o600))
	if _, err = op.ReadLifetimeRegistration(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("noncanonical registration read error = %v, want evidence fault", err)
	}
}

func TestInspectionLifetimeLaunchesRejectGapsAndOverflow(t *testing.T) {
	t.Run("gap", func(t *testing.T) {
		_, op := opfixture.OpenOwned(t, OpenOperation)
		lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
		var err error
		registrationDigest, err := op.LifetimeRegistrationDigest()
		opfixture.Must(t, err)
		putInspectionLifetimeLaunch(t, op, registrationDigest, 2)
		if _, err = op.ReadLifetimeLaunches(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("gap read error = %v, want identity mismatch", err)
		}
		if _, err = op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 3, PID: 1003, ProcessStart: "inspection-start-3", PGID: 1003}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("launch after gap error = %v, want identity mismatch", err)
		}
	})

	t.Run("filename-sequence-conflict", func(t *testing.T) {
		_, op := opfixture.OpenOwned(t, OpenOperation)
		lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
		var err error
		registrationDigest, err := op.LifetimeRegistrationDigest()
		opfixture.Must(t, err)
		putInspectionLifetimeLaunchAt(t, op, registrationDigest, 1, 2)
		if _, err = op.ReadLifetimeLaunches(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("filename/sequence conflict error = %v, want identity mismatch", err)
		}
	})

	t.Run("overflow", func(t *testing.T) {
		_, op := opfixture.OpenOwned(t, OpenOperation)
		lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
		var err error
		registrationDigest, err := op.LifetimeRegistrationDigest()
		opfixture.Must(t, err)
		// The inventory refuses a record named beyond the shared namespace
		// before reading any record; writing a full namespace is unnecessary.
		putInspectionLifetimeLaunch(t, op, registrationDigest, 1)
		putInspectionLifetimeLaunch(t, op, registrationDigest, launchset.MaxLifetimeLaunches+1)
		if _, err = op.ReadLifetimeLaunches(); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("overflow read error = %v, want evidence fault", err)
		}
		if _, err = op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: launchset.MaxLifetimeLaunches + 1, PID: 1065, ProcessStart: "inspection-start-65", PGID: 1065}); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("overflow write error = %v, want evidence fault", err)
		}
	})
}

func TestInspectionLifetimeTerminationFencesChangedLaunchSet(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
	var err error
	_, err = op.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1001, ProcessStart: "inspection-start-1", PGID: 1001})
	opfixture.Must(t, err)
	_, err = op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationRecovery)
	opfixture.Must(t, err)

	registrationDigest, err := op.LifetimeRegistrationDigest()
	opfixture.Must(t, err)
	putInspectionLifetimeLaunch(t, op, registrationDigest, 2)
	if _, err = op.ReadLifetimeTermination(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("fenced termination read error = %v, want identity mismatch", err)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.TerminationName)); err != nil {
		t.Fatalf("termination record disappeared: %v", err)
	}
}

func TestInspectionLifetimeIntentAndWorkerRecords(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	intent, err := op.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "inspection-scope-plan-v1",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	})
	opfixture.Must(t, err)
	replayedIntent, err := op.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "inspection-scope-plan-v1",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	})
	opfixture.Must(t, err)
	if *replayedIntent != *intent {
		t.Fatalf("intent replay changed winner: first=%+v replay=%+v", intent, replayedIntent)
	}
	if _, err = op.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "different-plan",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting intent error = %v, want identity mismatch", err)
	}
	if _, err = op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-start-1", BootID: facts.BootID}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worker before registration error = %v, want missing registration", err)
	}
	registration, err := op.RecordLifetimeRegistration(facts)
	opfixture.Must(t, err)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-start-1", BootID: facts.BootID})
	opfixture.Must(t, err)
	if worker.RegistrationSHA256 == "" || worker.RegistrationSHA256 != digestInspectionLifetimeRecord(t, registration) {
		t.Fatalf("worker registration binding = %+v", worker)
	}
	replayedWorker, err := op.ReadLifetimeWorkerContext(t.Context())
	opfixture.Must(t, err)
	if *replayedWorker != *worker {
		t.Fatalf("worker read changed winner: first=%+v replay=%+v", worker, replayedWorker)
	}
	if _, err = op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1002, ProcessStart: "inspection-start-2", BootID: facts.BootID}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting worker error = %v, want identity mismatch", err)
	}
	path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerName)
	data, err := os.ReadFile(path)
	opfixture.Must(t, err)
	var tampered lifetimerecord.LifetimeWorkerRecord
	opfixture.Must(t, controlrecord.DecodeStrict(data, &tampered))
	tampered.RegistrationSHA256 = taskdigest.ComputeSHA256([]byte("other-registration"))
	data, err = controlrecord.MarshalCanonical(tampered)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = op.ReadLifetimeWorker(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("tampered worker digest error = %v, want identity mismatch", err)
	}
}

func TestInspectionLifetimeWorkerWaitRecordsValidResultsAndQualification(t *testing.T) {
	observedAt := time.Date(2026, time.October, 11, 11, 30, 0, 0, time.UTC)
	t.Run("exact-unqualified", func(t *testing.T) {
		_, op := opfixture.OpenOwned(t, OpenOperation)
		facts := lifetimefacts.LifetimeRegistrationFacts{
			ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
			Assurance: lifetimerecord.LifetimeAssuranceExact,
			ScopeID:   "/sys/fs/cgroup/inspection-wait",
			BootID:    "inspection-exact-boot",
			Deadline:  op.Deadline(),
		}
		lifetimefixture.Register(t, op, facts)
		first, err := op.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
			ChildPID:   701,
			Result:     lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:   lifetimefixture.ExitCode(0),
			ObservedAt: observedAt,
		})
		opfixture.Must(t, err)
		if lifetimerecord.LifetimeWorkerWaitIsQualified(first) || first.WorkerSHA256 != "" {
			t.Fatalf("exact wait unexpectedly qualified: %+v", first)
		}
		read, err := op.ReadLifetimeWorkerWait()
		opfixture.Must(t, err)
		if !reflect.DeepEqual(first, read) {
			t.Fatalf("unqualified wait read changed winner: first=%+v read=%+v", first, read)
		}
	})
	t.Run("cooperative-not-started", func(t *testing.T) {
		_, op := opfixture.OpenOwned(t, OpenOperation)
		lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
		first, err := op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			Result: lifetimerecord.LifetimeWorkerWaitNotStarted, ObservedAt: observedAt,
		})
		opfixture.Must(t, err)
		if !lifetimerecord.LifetimeWorkerWaitProvesNotStarted(first) {
			t.Fatalf("worker disposition = %+v, want not-started", first)
		}
		read, err := op.ReadLifetimeWorkerWaitContext(t.Context())
		opfixture.Must(t, err)
		if !reflect.DeepEqual(first, read) {
			t.Fatalf("not-started read changed winner: first=%+v read=%+v", first, read)
		}
	})

	for _, test := range []struct {
		name     string
		result   lifetimerecord.LifetimeWorkerWaitResult
		exitCode *int
	}{
		{name: "success", result: lifetimerecord.LifetimeWorkerWaitSuccess, exitCode: lifetimefixture.ExitCode(0)},
		{name: "exit-error", result: lifetimerecord.LifetimeWorkerWaitExitError, exitCode: lifetimefixture.ExitCode(-1)},
		{name: "wait-error", result: lifetimerecord.LifetimeWorkerWaitError},
	} {
		t.Run("qualified-"+test.name, func(t *testing.T) {
			recordQualifiedInspectionLifetimeWorkerWait(t, test.result, test.exitCode, observedAt)
		})
	}
}

func recordQualifiedInspectionLifetimeWorkerWait(
	t *testing.T,
	result lifetimerecord.LifetimeWorkerWaitResult,
	exitCode *int,
	observedAt time.Time,
) {
	t.Helper()
	store, op := opfixture.OpenOwned(t, OpenOperation)
	registration := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, registration)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID:          1001,
		ProcessStart: "inspection-wait-start",
		BootID:       registration.BootID,
	})
	opfixture.Must(t, err)
	workerDigest := lifetimefixture.WorkerDigest(t, worker)
	var wantExitCode *int
	if exitCode != nil {
		wantExitCode = lifetimefixture.ExitCode(*exitCode)
	}
	first, err := op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       result,
		ExitCode:     exitCode,
		ObservedAt:   observedAt,
	})
	opfixture.Must(t, err)
	if !lifetimerecord.LifetimeWorkerWaitIsQualified(first) || first.WorkerSHA256 != workerDigest {
		t.Fatalf("qualified wait binding = %+v, want worker %q", first, workerDigest)
	}
	if first.ChildPID != 1001 || first.Result != result || !reflect.DeepEqual(first.ExitCode, wantExitCode) {
		t.Fatalf("qualified wait facts = %+v, want child 1001 result=%q exit=%v", first, result, wantExitCode)
	}
	read, err := op.ReadLifetimeWorkerWaitContext(t.Context())
	opfixture.Must(t, err)
	if !reflect.DeepEqual(first, read) {
		t.Fatalf("qualified wait read changed winner: first=%+v read=%+v", first, read)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerWaitName)); err != nil {
		t.Fatalf("worker wait record missing: %v", err)
	}
}

func TestInspectionLifetimeWorkerWaitRejectsWrongIdentityAndConflicts(t *testing.T) {
	t.Run("wrong-worker-and-pid", testInspectionWaitRejectsWrongWorkerAndPID)
	t.Run("conflicting-replay-and-malformed-winner", testInspectionWaitRejectsConflictAndMalformedWinner)
}

// A started worker whose identity was never persisted still has an exact
// child Wait. Closure policy, not the store, decides whether it closes.
func TestInspectionLifetimeWorkerWaitAcceptsUnboundCooperativeWait(t *testing.T) {
	_, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	first, err := op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 123,
		Result:   lifetimerecord.LifetimeWorkerWaitExitError,
		ExitCode: lifetimefixture.ExitCode(1),
	})
	opfixture.Must(t, err)
	if lifetimerecord.LifetimeWorkerWaitIsQualified(first) || first.ChildPID != 123 || first.Result != lifetimerecord.LifetimeWorkerWaitExitError {
		t.Fatalf("unbound cooperative wait = %+v", first)
	}
	read, err := op.ReadLifetimeWorkerWaitContext(t.Context())
	opfixture.Must(t, err)
	if !reflect.DeepEqual(first, read) {
		t.Fatalf("unbound wait read changed winner: first=%+v read=%+v", first, read)
	}
}

func testInspectionWaitRejectsWrongWorkerAndPID(t *testing.T) {
	t.Helper()
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-wait-start", BootID: facts.BootID})
	opfixture.Must(t, err)
	workerDigest := lifetimefixture.WorkerDigest(t, worker)
	waitFacts := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256([]byte("other-worker")),
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     lifetimefixture.ExitCode(0),
	}
	if _, err = op.RecordLifetimeWorkerWait(waitFacts); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong worker digest error = %v, want identity mismatch", err)
	}
	waitFacts.WorkerSHA256 = workerDigest
	waitFacts.ChildPID++
	if _, err = op.RecordLifetimeWorkerWait(waitFacts); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong worker PID error = %v, want identity mismatch", err)
	}
	waitFacts.ChildPID = worker.PID
	_, err = op.RecordLifetimeWorkerWait(waitFacts)
	opfixture.Must(t, err)

	path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerWaitName)
	data, err := os.ReadFile(path)
	opfixture.Must(t, err)
	var record lifetimerecord.LifetimeWorkerWaitRecord
	opfixture.Must(t, controlrecord.DecodeStrict(data, &record))
	record.RegistrationSHA256 = taskdigest.ComputeSHA256([]byte("other-registration"))
	data, err = controlrecord.MarshalCanonical(record)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = op.ReadLifetimeWorkerWait(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong registration read error = %v, want identity mismatch", err)
	}
}

func testInspectionWaitRejectsConflictAndMalformedWinner(t *testing.T) {
	t.Helper()
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-wait-start", BootID: facts.BootID})
	opfixture.Must(t, err)
	workerDigest := lifetimefixture.WorkerDigest(t, worker)
	firstFacts := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     lifetimefixture.ExitCode(0),
		ObservedAt:   time.Date(2026, time.October, 11, 11, 31, 0, 0, time.UTC),
	}
	first, err := op.RecordLifetimeWorkerWait(firstFacts)
	opfixture.Must(t, err)
	replayFacts := firstFacts
	replayFacts.ObservedAt = time.Date(2026, time.October, 11, 12, 31, 0, 0, time.UTC)
	replay, err := op.RecordLifetimeWorkerWaitContext(t.Context(), replayFacts)
	opfixture.Must(t, err)
	if !reflect.DeepEqual(first, replay) {
		t.Fatalf("exact replay changed winner: first=%+v replay=%+v", first, replay)
	}
	conflict := firstFacts
	conflict.Result = lifetimerecord.LifetimeWorkerWaitExitError
	conflict.ExitCode = lifetimefixture.ExitCode(-1)
	// A conflicting candidate never replaces the verified winner: the writer
	// returns that winner with the typed conflict (#253).
	kept, err := op.RecordLifetimeWorkerWait(conflict)
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, task.ErrInvariantFault) || !reflect.DeepEqual(kept, first) {
		t.Fatalf("conflicting wait = %+v, %v; want the unchanged winner with a typed conflict", kept, err)
	}

	path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerWaitName)
	data, err := os.ReadFile(path)
	opfixture.Must(t, err)
	var malformed lifetimerecord.LifetimeWorkerWaitRecord
	opfixture.Must(t, controlrecord.DecodeStrict(data, &malformed))
	malformed.Result = "not-a-result"
	data, err = controlrecord.MarshalCanonical(malformed)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = op.ReadLifetimeWorkerWaitContext(t.Context()); !errors.Is(err, taskfault.ErrInvalidEnum) {
		t.Fatalf("malformed wait read error = %v, want invalid enum", err)
	}
}

func TestInspectionLifetimeWorkerWaitReplayReacknowledgesAmbiguousWinner(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-wait-start", BootID: facts.BootID})
	opfixture.Must(t, err)
	workerDigest := lifetimefixture.WorkerDigest(t, worker)
	waitFacts := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     lifetimefixture.ExitCode(0),
		ObservedAt:   time.Date(2026, time.October, 11, 11, 32, 0, 0, time.UTC),
	}
	store.SetFaultInjector(&inspectionLifetimeWorkerWaitPostLinkFault{})
	if _, err = op.RecordLifetimeWorkerWait(waitFacts); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("wait post-link error = %v, want uncertain durability", err)
	}
	store.SetFaultInjector(nil)
	if _, err = op.ReadLifetimeWorkerWait(); err != nil {
		t.Fatalf("ambiguous wait winner was not readable: %v", err)
	}
	replayed, err := op.RecordLifetimeWorkerWaitContext(t.Context(), waitFacts)
	opfixture.Must(t, err)
	if replayed.ObservedAt != waitFacts.ObservedAt.Format(time.RFC3339Nano) {
		t.Fatalf("wait replay changed timestamp: got=%q want=%q", replayed.ObservedAt, waitFacts.ObservedAt.Format(time.RFC3339Nano))
	}
}

func TestInspectionLifetimeWorkerWaitReadRevalidatesUpstreamDigests(t *testing.T) {
	t.Run("registration-digest", func(t *testing.T) {
		store, op := opfixture.OpenOwned(t, OpenOperation)
		facts := lifetimefixture.Facts(op.Deadline())
		lifetimefixture.Register(t, op, facts)
		worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-wait-start", BootID: facts.BootID})
		opfixture.Must(t, err)
		workerDigest := lifetimefixture.WorkerDigest(t, worker)
		_, err = op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: workerDigest,
			ChildPID:     worker.PID,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     lifetimefixture.ExitCode(0),
		})
		opfixture.Must(t, err)

		path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.RegistrationName)
		data, err := os.ReadFile(path)
		opfixture.Must(t, err)
		var registration lifetimerecord.LifetimeRegistrationRecord
		opfixture.Must(t, controlrecord.DecodeStrict(data, &registration))
		registration.ScopeID = "inspection-process-group-mutated"
		data, err = controlrecord.MarshalCanonical(registration)
		opfixture.Must(t, err)
		opfixture.Must(t, os.WriteFile(path, data, 0o600))
		if _, err = op.ReadLifetimeWorkerWait(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("upstream registration mutation error = %v, want identity mismatch", err)
		}
	})

	t.Run("worker-digest", func(t *testing.T) {
		store, op := opfixture.OpenOwned(t, OpenOperation)
		facts := lifetimefixture.Facts(op.Deadline())
		lifetimefixture.Register(t, op, facts)
		worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1001, ProcessStart: "inspection-wait-start", BootID: facts.BootID})
		opfixture.Must(t, err)
		workerDigest := lifetimefixture.WorkerDigest(t, worker)
		_, err = op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: workerDigest,
			ChildPID:     worker.PID,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     lifetimefixture.ExitCode(0),
		})
		opfixture.Must(t, err)

		path := filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerName)
		data, err := os.ReadFile(path)
		opfixture.Must(t, err)
		var mutated lifetimerecord.LifetimeWorkerRecord
		opfixture.Must(t, controlrecord.DecodeStrict(data, &mutated))
		mutated.ProcessStart = "inspection-wait-start-mutated"
		data, err = controlrecord.MarshalCanonical(mutated)
		opfixture.Must(t, err)
		opfixture.Must(t, os.WriteFile(path, data, 0o600))
		if _, err = op.ReadLifetimeWorkerWaitContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("upstream worker mutation error = %v, want identity mismatch", err)
		}
	})
}

type inspectionLifetimeWorkerWaitPostLinkFault struct{ faultfixture.BaseFaultInjector }

func (*inspectionLifetimeWorkerWaitPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == controlpath.WorkerWaitName {
		return errors.New("injected inspection lifetime worker wait post-link failure")
	}
	return nil
}

func digestInspectionLifetimeRecord(t *testing.T, record *lifetimerecord.LifetimeRegistrationRecord) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	opfixture.Must(t, err)
	return taskdigest.ComputeSHA256(data)
}

func TestInspectionLifetimeRegistrationRequiresIntentForNewWrites(t *testing.T) {
	_, op := opfixture.OpenOwned(t, OpenOperation)
	if _, err := op.RecordLifetimeRegistration(lifetimefixture.Facts(op.Deadline())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration without intent error = %v, want missing intent", err)
	}
}

func TestInspectionLifetimeLegacyRegistrationReadRemainsCompatible(t *testing.T) {
	store, op := opfixture.OpenOwned(t, OpenOperation)
	request := op.Request()
	facts := lifetimefixture.Facts(op.Deadline())
	legacy := lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        request.RootID,
		TaskID:        request.TaskID,
		OwnerKind:     lifetimerecord.LifetimeOwnerInspection,
		OwnerSHA256:   op.Digest(),
		ScopeKind:     facts.ScopeKind,
		Assurance:     facts.Assurance,
		ScopeID:       facts.ScopeID,
		BootID:        facts.BootID,
		Deadline:      request.Deadline,
		CreatedAt:     request.CreatedAt,
	}
	opfixture.Must(t, lifetimerecord.ValidateLifetimeRegistrationRecord(&legacy))
	created, err := op.control.Put(controlpath.RegistrationName, legacy)
	opfixture.Must(t, err)
	if !created {
		t.Fatal("legacy registration was not created")
	}
	read, err := op.ReadLifetimeRegistrationContext(t.Context())
	opfixture.Must(t, err)
	if *read != legacy {
		t.Fatalf("legacy registration changed on read: got=%+v want=%+v", read, legacy)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "inspections", request.TaskID, controlpath.IntentName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy read unexpectedly created intent: %v", err)
	}
}
