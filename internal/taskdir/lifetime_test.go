package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeLegacyRegistrationReadRemainsCompatible(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	_, _, spec, meta, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	owner, err := lifetimerecord.LifetimeTaskOwnerSHA256(spec, meta)
	testassert.Must(t, err)
	legacy := lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		TaskID:        td.TaskID,
		OwnerKind:     lifetimerecord.LifetimeOwnerTask,
		OwnerSHA256:   owner,
		ScopeKind:     lifetimerecord.LifetimeScopeProcessGroup,
		Assurance:     lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:       "process-group:legacy",
		BootID:        "boot-token",
		Deadline:      time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	testassert.Must(t, lifetimerecord.ValidateLifetimeRegistrationRecord(&legacy))
	testassert.Must(t, td.store.mkdir(filepath.Join(td.Dir, lifetimepath.Directory), td.store.faultInjector))
	testassert.Must(t, td.recordSame(filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName), legacy, func() (bool, error) {
		return false, os.ErrNotExist
	}))
	read, err := td.ReadLifetimeRegistration()
	testassert.Must(t, err)
	if *read != legacy {
		t.Fatalf("legacy registration changed on read: got=%+v want=%+v", read, legacy)
	}
}

func TestLifetimeRecordsBindLaunchSetAndFenceTermination(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })

	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
		Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopePlan: "cgroup-plan-v1",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	registration, err := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
		Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopeID:   "/sys/fs/cgroup/delegate-test",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	if registration.TaskID != td.TaskID || registration.Deadline != deadline.Format(time.RFC3339Nano) {
		t.Fatalf("unexpected registration: %+v", registration)
	}

	for sequence := uint64(1); sequence <= 2; sequence++ {
		_, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{
			Sequence: sequence, PID: 100 + int(sequence), ProcessStart: "native:start", PGID: 100 + int(sequence),
		})
		testassert.Must(t, err)
	}
	launches, err := td.ReadLifetimeLaunches()
	testassert.Must(t, err)
	if len(launches) != 2 || launches[0].Sequence != 1 || launches[1].Sequence != 2 {
		t.Fatalf("unexpected lifetime launches: %+v", launches)
	}

	termination, err := td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	if termination.LaunchCount != 2 || !termination.ScopeEmpty {
		t.Fatalf("unexpected termination: %+v", termination)
	}
	terminated, err := td.HasTerminatedLifetime(lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	if !terminated {
		t.Fatal("budget lifetime termination was not authoritative")
	}
	if _, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 3, PID: 103, ProcessStart: "native:start", PGID: 103}); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch after termination error = %v, want ErrTerminalTask", err)
	}
}

func TestLifetimePresentRecordsWithMissingPreparedInputAreNotAbsent(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-missing-prepared-input",
		BootID:    "missing-prepared-input-boot",
		Deadline:  deadline,
	})
	lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:missing-prepared-input",
		BootID:    "missing-prepared-input-boot",
		Deadline:  deadline,
	})
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "brief.md")))

	ready, err := td.StopTerminationReady()
	if ready {
		t.Fatal("present lifetime records with missing prepared input were treated as queue-only absence")
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing prepared input error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

func TestLifetimeLaunchAndTerminationRetainIdentityOnMissingRegistration(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-missing-registration",
		BootID:    "missing-registration-boot",
		Deadline:  deadline,
	})
	lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:missing-registration",
		BootID:    "missing-registration-boot",
		Deadline:  deadline,
	})
	_, err := td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1201, ProcessStart: "missing-registration-start", PGID: 1201})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationCompleted)
	testassert.Must(t, err)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)))

	if _, err = td.ReadLifetimeLaunches(); !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("launch read error = %v, want identity mismatch and os.ErrNotExist", err)
	}
	if _, err = td.ReadLifetimeTermination(); !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("termination read error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

func TestRecordLifetimeLaunchContextPreservesCancellation(t *testing.T) {
	t.Run("canceled during staging", func(t *testing.T) {
		store := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
		owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
		testassert.Must(t, err)
		t.Cleanup(func() { testassert.Must(t, owner.Release()) })
		deadline := time.Now().Add(time.Minute).UTC()
		lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
			ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
			Assurance: lifetimerecord.LifetimeAssuranceCooperative,
			ScopePlan: "process-group-plan-context-cancel",
			BootID:    "context-cancel-boot",
			Deadline:  deadline,
		})
		lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
			ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
			Assurance: lifetimerecord.LifetimeAssuranceCooperative,
			ScopeID:   "process-group:context-cancel",
			BootID:    "context-cancel-boot",
			Deadline:  deadline,
		})

		ctx, cancel := context.WithCancel(t.Context())
		store.SetFaultInjector(&cancelBeforeLifetimeStage{cancel: cancel})
		_, err = td.RecordLifetimeLaunchContext(ctx, lifetimefacts.LifetimeLaunchFacts{
			Sequence: 1, PID: 701, ProcessStart: "context-cancel-start", PGID: 701,
		})
		store.SetFaultInjector(nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled launch error = %v, want context.Canceled", err)
		}
		if _, statErr := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(1))); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("canceled launch record exists: %v", statErr)
		}
	})

	t.Run("expired before nested reads", func(t *testing.T) {
		store := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
		owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
		testassert.Must(t, err)
		t.Cleanup(func() { testassert.Must(t, owner.Release()) })
		deadline := time.Now().Add(time.Minute).UTC()
		lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
			ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
			Assurance: lifetimerecord.LifetimeAssuranceCooperative,
			ScopePlan: "process-group-plan-context-deadline",
			BootID:    "context-deadline-boot",
			Deadline:  deadline,
		})
		lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
			ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
			Assurance: lifetimerecord.LifetimeAssuranceCooperative,
			ScopeID:   "process-group:context-deadline",
			BootID:    "context-deadline-boot",
			Deadline:  deadline,
		})

		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		_, err = td.RecordLifetimeLaunchContext(ctx, lifetimefacts.LifetimeLaunchFacts{
			Sequence: 1, PID: 702, ProcessStart: "context-deadline-start", PGID: 702,
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired launch error = %v, want context.DeadlineExceeded", err)
		}
		if _, statErr := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(1))); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expired launch record exists: %v", statErr)
		}
	})
}

type cancelBeforeLifetimeStage struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
	stage  string
	once   sync.Once
}

func (f *cancelBeforeLifetimeStage) OnBeforeStageCreate(stage, _ string) error {
	f.stage = stage
	f.once.Do(f.cancel)
	return nil
}

func TestRecordLifetimeTerminationContextRejectsCancellationBeforeIO(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"nil", nil, context.Canceled},
		{"canceled", canceled, context.Canceled},
		{"expired", expired, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var td *TaskDir
			record, err := td.RecordLifetimeTerminationContext(tc.ctx, lifetimerecord.LifetimeTerminationRecovery)
			if record != nil || !errors.Is(err, tc.want) {
				t.Fatalf("termination = %+v, %v; want %v before I/O", record, err, tc.want)
			}
		})
	}
}

func TestRecordLifetimeTerminationContextCancellationBeforeStage(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
	_, err := td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 702, ProcessStart: "termination-context-launch", PGID: 702})
	testassert.Must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hook := &cancelBeforeControlStage{cancel: cancel}
	td.store.SetFaultInjector(hook)
	record, err := td.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationRecovery)
	td.store.SetFaultInjector(nil)
	if record != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("termination = %+v, %v; want cancellation before staging", record, err)
	}
	if hook.stage == "" {
		t.Fatal("cancellation did not reach the nested staging boundary")
	}
	for _, path := range []string{hook.stage, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)} {
		if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("canceled termination left %s: %v", path, statErr)
		}
	}
	record, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	if record.LaunchCount != 1 || !record.ScopeEmpty {
		t.Fatalf("retry lost the termination binding: %+v", record)
	}
}

func TestRecordLifetimeTerminationContextCompletesStartedWriteAndPreservesReplay(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hook := &cancelAtLifetimeStageBarrier{cancel: cancel}
	td.store.SetFaultInjector(hook)
	record, err := td.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationRecovery)
	td.store.SetFaultInjector(nil)
	if record != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("termination = %+v, %v; want canceled final observation", record, err)
	}
	if hook.stage == "" {
		t.Fatal("termination did not reach durable staging")
	}
	if _, statErr := os.Lstat(hook.stage); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancellation interrupted owned stage cleanup: %v", statErr)
	}
	winner, err := td.ReadLifetimeTermination()
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
	before := testfiles.Read(t, path)
	replayed, err := td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	if !reflect.DeepEqual(replayed, winner) {
		t.Fatalf("termination replay changed winner: first=%+v replay=%+v", winner, replayed)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting termination replay error = %v, want identity mismatch", err)
	}
	if !reflect.DeepEqual(testfiles.Read(t, path), before) {
		t.Fatal("termination replay changed persisted winner bytes")
	}
}

type cancelAtLifetimeStageBarrier struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
	stage  string
}

func (f *cancelAtLifetimeStageBarrier) OnBeforeStageCreate(stage, _ string) error {
	f.stage = stage
	return nil
}

func (f *cancelAtLifetimeStageBarrier) OnStageBarrier(_ string) error {
	f.cancel()
	return nil
}

type lifetimeContextWriter struct {
	name  string
	setup func(*testing.T) (*TaskDir, string)
	write func(context.Context, *TaskDir) error
	read  func(context.Context, *TaskDir) error
}

type lifetimeContextWriterFacts struct {
	intent       lifetimefacts.LifetimeIntentFacts
	registration lifetimefacts.LifetimeRegistrationFacts
	worker       lifetimefacts.LifetimeWorkerFacts
	wait         lifetimefacts.LifetimeWorkerWaitFacts
}

func lifetimeContextWriters() []lifetimeContextWriter {
	facts := newLifetimeContextWriterFacts()
	writers := lifetimeContextIntentWriters(facts)
	return append(writers, lifetimeContextWorkerWriters(facts)...)
}

func newLifetimeContextWriterFacts() lifetimeContextWriterFacts {
	deadline := time.Date(2026, time.October, 11, 12, 0, 0, 0, time.UTC)
	intent := lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "context-writer-plan",
		BootID:    "context-writer-boot",
		Deadline:  deadline,
	}
	registration := lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "context-writer-scope",
		BootID:    intent.BootID,
		Deadline:  deadline,
	}
	worker := lifetimefacts.LifetimeWorkerFacts{PID: 913, ProcessStart: "context-writer-start", BootID: intent.BootID}
	wait := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: "",
		ChildPID:     0,
		Result:       lifetimerecord.LifetimeWorkerWaitNotStarted,
		ObservedAt:   time.Date(2026, time.October, 11, 12, 1, 0, 0, time.UTC),
	}
	return lifetimeContextWriterFacts{intent: intent, registration: registration, worker: worker, wait: wait}
}

func lifetimeContextIntentWriters(facts lifetimeContextWriterFacts) []lifetimeContextWriter {
	return []lifetimeContextWriter{
		{
			name: "intent",
			setup: func(t *testing.T) (*TaskDir, string) {
				t.Helper()
				fixtureStore := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
				return td, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.IntentName)
			},
			write: func(ctx context.Context, td *TaskDir) error {
				_, err := td.RecordLifetimeIntentContext(ctx, facts.intent)
				return err
			},
			read: func(ctx context.Context, td *TaskDir) error {
				_, err := td.ReadLifetimeIntentContext(ctx)
				return err
			},
		},
		{
			name: "registration",
			setup: func(t *testing.T) (*TaskDir, string) {
				t.Helper()
				fixtureStore := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
				lifetimefixture.Intent(t, td, facts.intent)
				return td, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
			},
			write: func(ctx context.Context, td *TaskDir) error {
				_, err := td.RecordLifetimeRegistrationContext(ctx, facts.registration)
				return err
			},
			read: func(ctx context.Context, td *TaskDir) error {
				_, err := td.ReadLifetimeRegistrationContext(ctx)
				return err
			},
		},
	}
}

func lifetimeContextWorkerWriters(facts lifetimeContextWriterFacts) []lifetimeContextWriter {
	return []lifetimeContextWriter{
		{
			name: "worker",
			setup: func(t *testing.T) (*TaskDir, string) {
				t.Helper()
				fixtureStore := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
				lifetimefixture.Intent(t, td, facts.intent)
				lifetimefixture.Registration(t, td, facts.registration)
				return td, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName)
			},
			write: func(ctx context.Context, td *TaskDir) error {
				_, err := td.RecordLifetimeWorkerContext(ctx, facts.worker)
				return err
			},
			read: func(ctx context.Context, td *TaskDir) error {
				_, err := td.ReadLifetimeWorkerContext(ctx)
				return err
			},
		},
		{
			name: "worker-wait",
			setup: func(t *testing.T) (*TaskDir, string) {
				t.Helper()
				fixtureStore := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
				lifetimefixture.Intent(t, td, facts.intent)
				lifetimefixture.Registration(t, td, facts.registration)
				return td, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)
			},
			write: func(ctx context.Context, td *TaskDir) error {
				_, err := td.RecordLifetimeWorkerWaitContext(ctx, facts.wait)
				return err
			},
			read: func(ctx context.Context, td *TaskDir) error {
				_, err := td.ReadLifetimeWorkerWaitContext(ctx)
				return err
			},
		},
	}
}

func TestRecordLifetimeContextWritersRejectCancellationBeforeIO(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	for _, writer := range lifetimeContextWriters() {
		t.Run(writer.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				ctx  context.Context
				want error
			}{
				{name: "nil", want: context.Canceled},
				{name: "canceled", ctx: canceled, want: context.Canceled},
				{name: "expired", ctx: expired, want: context.DeadlineExceeded},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var td *TaskDir
					err := writer.write(tc.ctx, td)
					if !errors.Is(err, tc.want) {
						t.Fatalf("writer error = %v, want %v before I/O", err, tc.want)
					}
				})
			}
		})
	}
}

func TestRecordLifetimeContextWritersCancelBeforeStagingWithoutWinner(t *testing.T) {
	for _, writer := range lifetimeContextWriters() {
		t.Run(writer.name, func(t *testing.T) {
			td, path := writer.setup(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hook := &cancelBeforeLifetimeStage{cancel: cancel}
			td.store.SetFaultInjector(hook)
			err := writer.write(ctx, td)
			td.store.SetFaultInjector(nil)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("writer error = %v, want context.Canceled", err)
			}
			if hook.stage == "" {
				t.Fatal("writer did not reach the staging boundary")
			}
			if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("canceled writer published %s: %v", path, statErr)
			}
		})
	}
}

func TestRecordLifetimeContextWritersCompleteStartedWriteAndReplayImmutable(t *testing.T) {
	for _, writer := range lifetimeContextWriters() {
		t.Run(writer.name, func(t *testing.T) {
			td, path := writer.setup(t)
			ctx, cancel := context.WithCancel(t.Context())
			hook := &cancelAtLifetimeStageBarrier{cancel: cancel}
			td.store.SetFaultInjector(hook)
			err := writer.write(ctx, td)
			td.store.SetFaultInjector(nil)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("writer error = %v, want context.Canceled after durable staging", err)
			}
			if hook.stage == "" {
				t.Fatal("writer did not reach durable staging")
			}
			if _, statErr := os.Lstat(hook.stage); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("writer left owned stage %s: %v", hook.stage, statErr)
			}
			if err := writer.read(t.Context(), td); err != nil {
				t.Fatalf("durable winner could not be replayed: %v", err)
			}
			before := testfiles.Read(t, path)
			if err := writer.write(t.Context(), td); err != nil {
				t.Fatalf("exact replay failed: %v", err)
			}
			if after := testfiles.Read(t, path); !reflect.DeepEqual(after, before) {
				t.Fatal("exact replay changed persisted winner bytes")
			}
		})
	}
}

func TestRecordLifetimeContextWritersPreservePersistenceDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
	}{
		{name: "shorter caller deadline", timeout: persisttime.Fallback / 2},
		{name: "longer caller deadline", timeout: 2 * persisttime.Fallback},
		{name: "background fallback", timeout: 0},
	} {
		for _, writer := range lifetimeContextWriters() {
			writer := writer
			t.Run(tc.name+"/"+writer.name, func(t *testing.T) {
				testLifetimeContextWriterDeadline(t, writer, tc.timeout)
			})
		}
	}
}

func testLifetimeContextWriterDeadline(t *testing.T, writer lifetimeContextWriter, callerTimeout time.Duration) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		td, path := writer.setup(t)
		testassert.Must(t, td.store.maintLock.LockEX(t.Context()))
		ctx := context.Background()
		timeout := persisttime.Fallback
		if callerTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, callerTimeout)
			defer cancel()
			timeout = callerTimeout
		}
		completed := make(chan error, 1)
		go func() { completed <- writer.write(ctx, td) }()
		joined := false
		defer func() {
			unlockErr := td.store.maintLock.Unlock()
			if !joined {
				<-completed
			}
			testassert.Must(t, unlockErr)
		}()
		synctest.Wait()
		time.Sleep(timeout / 2)
		synctest.Wait()
		select {
		case err := <-completed:
			joined = true
			t.Fatalf("writer stopped before selected deadline: %v", err)
		default:
		}
		time.Sleep(timeout - timeout/2)
		synctest.Wait()
		select {
		case err := <-completed:
			joined = true
			if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, task.ErrLockBusy) {
				t.Fatalf("writer error = %v, want selected maintenance-lock deadline", err)
			}
		default:
			t.Fatal("writer ignored its selected deadline")
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired writer published a record: %v", err)
		}
	})
}

func TestRecordLifetimeTerminationContextPreservesPersistenceDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
	}{
		{"shorter caller deadline", persisttime.Fallback / 2},
		{"longer caller deadline", 2 * persisttime.Fallback},
		{"background fallback", 0},
	} {
		t.Run(tc.name, func(t *testing.T) { testLifetimeTerminationDeadline(t, tc.timeout) })
	}
}

func testLifetimeTerminationDeadline(t *testing.T, callerTimeout time.Duration) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		workerStore := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
		testassert.Must(t, td.store.maintLock.LockEX(t.Context()))
		ctx := context.Background()
		timeout := persisttime.Fallback
		if callerTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, callerTimeout)
			defer cancel()
			timeout = callerTimeout
		}
		completed := make(chan error, 1)
		go func() {
			_, err := td.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationRecovery)
			completed <- err
		}()
		joined := false
		defer func() {
			unlockErr := td.store.maintLock.Unlock()
			if !joined {
				<-completed
			}
			testassert.Must(t, unlockErr)
		}()
		// Wait establishes lock contention. Sleep advances only synctest's
		// clock, so host scheduling cannot consume the operation's deadline.
		synctest.Wait()
		time.Sleep(timeout / 2)
		synctest.Wait()
		select {
		case err := <-completed:
			joined = true
			t.Fatalf("termination stopped before its selected deadline: %v", err)
		default:
		}
		time.Sleep(timeout - timeout/2)
		synctest.Wait()
		select {
		case err := <-completed:
			joined = true
			if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, task.ErrLockBusy) {
				t.Fatalf("termination error = %v, want the selected maintenance-lock deadline", err)
			}
		default:
			t.Fatal("termination ignored its selected deadline")
		}
		if _, err := os.Lstat(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired termination published a record: %v", err)
		}
	})
}

type lifetimeContextRead struct {
	name string
	read func(context.Context) error
}

type lifetimeErrHookContext struct {
	context.Context
	onErr func(int)
	calls int
}

func (c *lifetimeErrHookContext) Err() error {
	c.calls++
	if c.onErr != nil {
		c.onErr(c.calls)
	}
	return c.Context.Err()
}

func readLifetimeAfterRemovingDependency(t *testing.T, path string, checksAfterReread int, read func(context.Context) error) error {
	t.Helper()
	calibration := &lifetimeErrHookContext{Context: t.Context()}
	if err := read(calibration); err != nil {
		t.Fatalf("calibration read: %v", err)
	}
	if calibration.calls <= checksAfterReread {
		t.Fatalf("calibration context Err calls = %d, want reread boundary", calibration.calls)
	}
	removeAt := calibration.calls - checksAfterReread
	var removeErr error
	actual := &lifetimeErrHookContext{
		Context: t.Context(),
		onErr: func(call int) {
			if call == removeAt {
				removeErr = os.Remove(path)
			}
		},
	}
	err := read(actual)
	if removeErr != nil {
		t.Fatalf("remove dependency at reread boundary: %v", removeErr)
	}
	return err
}

func lifetimeContextReads(td *TaskDir) []lifetimeContextRead {
	return []lifetimeContextRead{
		{"intent", func(ctx context.Context) error { _, err := td.ReadLifetimeIntentContext(ctx); return err }},
		{"registration", func(ctx context.Context) error { _, err := td.ReadLifetimeRegistrationContext(ctx); return err }},
		{"registration-digest", func(ctx context.Context) error { _, err := td.LifetimeRegistrationDigestContext(ctx); return err }},
		{"worker", func(ctx context.Context) error { _, err := td.ReadLifetimeWorkerContext(ctx); return err }},
		{"worker-digest", func(ctx context.Context) error { _, err := td.LifetimeWorkerDigestContext(ctx); return err }},
		{"worker-wait", func(ctx context.Context) error { _, err := td.ReadLifetimeWorkerWaitContext(ctx); return err }},
		{"worker-wait-binding", func(ctx context.Context) error {
			_, err := td.lifetimeWorkerWaitBindingContext(ctx)
			return err
		}},
		{"launch", func(ctx context.Context) error { _, err := td.readLifetimeLaunchContext(ctx, 1); return err }},
		{"launches", func(ctx context.Context) error { _, err := td.ReadLifetimeLaunchesContext(ctx); return err }},
		{"termination", func(ctx context.Context) error { _, err := td.ReadLifetimeTerminationContext(ctx); return err }},
		{"has-terminated", func(ctx context.Context) error { _, err := td.HasTerminatedLifetimeContext(ctx, ""); return err }},
		{"stop-ready", func(ctx context.Context) error { _, err := td.StopTerminationReadyContext(ctx); return err }},
	}
}

func TestLifetimeContextReadsRejectCancellationBeforeIO(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"nil", nil, context.Canceled},
		{"canceled", canceled, context.Canceled},
		{"expired", expired, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// No filesystem handle is available: reaching I/O would panic instead
			// of returning the caller's cancellation or deadline error.
			for _, operation := range lifetimeContextReads(nil) {
				t.Run(operation.name, func(t *testing.T) {
					if err := operation.read(tc.ctx); !errors.Is(err, tc.want) {
						t.Fatalf("read error = %v, want %v before I/O", err, tc.want)
					}
				})
			}
		})
	}
}

func TestLifetimeDigestRereadAbsenceIsValidationDependency(t *testing.T) {
	t.Run("registration-digest", func(t *testing.T) {
		workerStore := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
		path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
		err := readLifetimeAfterRemovingDependency(t, path, 2, func(ctx context.Context) error {
			_, err := td.LifetimeRegistrationDigestContext(ctx)
			return err
		})
		if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("registration digest error = %v, want identity mismatch and os.ErrNotExist", err)
		}
	})

	t.Run("worker-digest", func(t *testing.T) {
		workerStore := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName)
		err := readLifetimeAfterRemovingDependency(t, path, 1, func(ctx context.Context) error {
			_, err := td.LifetimeWorkerDigestContext(ctx)
			return err
		})
		if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("worker digest error = %v, want identity mismatch and os.ErrNotExist", err)
		}
	})

	t.Run("worker-registration-binding", func(t *testing.T) {
		workerStore := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
		err := readLifetimeAfterRemovingDependency(t, path, 2, func(ctx context.Context) error {
			_, err := td.ReadLifetimeWorkerContext(ctx)
			return err
		})
		if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("worker registration binding error = %v, want identity mismatch and os.ErrNotExist", err)
		}
	})
}

func TestLifetimeContextReadsPreserveDurableBindings(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
	_, err := td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 701, ProcessStart: "context-read-launch", PGID: 701})
	testassert.Must(t, err)
	wait, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: worker.PID,
		Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: new(0),
	})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	for _, operation := range lifetimeContextReads(td) {
		t.Run(operation.name, func(t *testing.T) { testassert.Must(t, operation.read(t.Context())) })
	}
	readWorker, err := td.ReadLifetimeWorkerContext(t.Context())
	testassert.Must(t, err)
	readWait, err := td.ReadLifetimeWorkerWaitContext(t.Context())
	testassert.Must(t, err)
	digest, err := td.LifetimeWorkerDigestContext(t.Context())
	testassert.Must(t, err)
	if !reflect.DeepEqual(worker, readWorker) || !reflect.DeepEqual(wait, readWait) || digest != workerDigest {
		t.Fatalf("context reads changed the durable worker/Wait binding: worker=%+v wait=%+v digest=%q", readWorker, readWait, digest)
	}
	terminated, err := td.HasTerminatedLifetimeContext(t.Context(), lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	ready, err := td.StopTerminationReadyContext(t.Context())
	testassert.Must(t, err)
	if !terminated || !ready {
		t.Fatalf("context reads lost completed lifetime authority: terminated=%t ready=%t", terminated, ready)
	}
	terminated, err = td.HasTerminatedLifetimeContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	if terminated {
		t.Fatal("context read accepted the wrong termination cause")
	}
}

func TestLifetimeMissingReadCannotEstablishAbsenceAfterCancellation(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := td.ReadLifetimeTerminationContext(ctx)
	if !errors.Is(err, os.ErrNotExist) || !task.RecordAbsent(err) {
		t.Fatalf("uncanceled missing-record read lost absence: %v", err)
	}
	cancel()
	// The store retains both errors when cancellation accompanies a missing
	// local read. A lifecycle decision must not discard that cancellation.
	interrupted := errors.Join(err, ctx.Err())
	if task.RecordAbsent(interrupted) {
		t.Fatal("canceled read established lifecycle absence")
	}
}

func TestStopObservationContextRejectsCancellationBeforeLifetimeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var td *TaskDir
	if err := td.recordStopObservationOwned(ctx, "budget", stopfacts.StopObservationFacts{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stop observation error = %v, want cancellation before lifetime I/O", err)
	}
}

func TestRecordLifetimeLaunchContextRetainsMaintenanceDeadline(t *testing.T) {
	workerStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
	store := td.store
	testassert.Must(t, store.maintLock.LockEX(t.Context()))
	locked := true
	defer func() {
		if locked {
			testassert.Must(t, store.maintLock.Unlock())
		}
	}()
	facts := lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 702, ProcessStart: "context-lock-deadline", PGID: 702}
	const promptly = 500 * time.Millisecond
	type launchReturn struct {
		err     error
		expired bool
		late    time.Duration
	}
	var got launchReturn
	// A slow host can use up a budget before the launch waits for the lock, and
	// that expiry carries no ErrLockBusy. It can also delay the return. Either
	// way the next budget is tried. A launch that waits by a limit of its own is
	// late for a shorter budget and early for a longer one.
	for budget := range hanglimit.Budgets {
		deadline := time.Now().Add(budget)
		ctx, cancel := context.WithDeadline(t.Context(), deadline)
		completed := make(chan launchReturn, 1)
		go func() {
			_, err := td.RecordLifetimeLaunchContext(ctx, facts)
			completed <- launchReturn{err: err, expired: ctx.Err() != nil, late: time.Since(deadline)}
		}()
		select {
		case got = <-completed:
		case <-time.After(hanglimit.Duration):
			cancel()
			testassert.Must(t, store.maintLock.Unlock())
			locked = false
			<-completed
			t.Fatal("lifetime launch ignored the caller deadline while maintenance was held")
		}
		cancel()
		if !got.expired {
			t.Fatalf("lifetime launch stopped before its deadline: %v", got.err)
		}
		if !errors.Is(got.err, context.DeadlineExceeded) || errors.Is(got.err, task.ErrLockBusy) && got.late < promptly {
			break
		}
	}
	testassert.Must(t, store.maintLock.Unlock())
	locked = false
	if !errors.Is(got.err, context.DeadlineExceeded) || !errors.Is(got.err, task.ErrLockBusy) {
		t.Fatalf("contended lifetime launch error = %v, want bounded lock deadline", got.err)
	}
	if got.late >= promptly {
		t.Fatalf("lifetime launch returned %v after its deadline", got.late)
	}
	if _, err := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(1))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired launch published a record: %v", err)
	}
	recorded, err := td.RecordLifetimeLaunchContext(t.Context(), facts)
	testassert.Must(t, err)
	if recorded.Sequence != facts.Sequence || recorded.PID != facts.PID {
		t.Fatalf("retry changed the launch identity: %+v", recorded)
	}
}
