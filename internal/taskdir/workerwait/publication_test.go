package workerwait_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestLifetimeWorkerWaitRecordsValidResultsAndQualification(t *testing.T) {
	observedAt := time.Date(2026, time.October, 11, 11, 30, 0, 0, time.UTC)
	t.Run("exact-unqualified", func(t *testing.T) {
		assertUnqualifiedLifetimeWorkerWait(t, lifetimerecord.LifetimeScopeCgroupV2, lifetimerecord.LifetimeAssuranceExact, observedAt)
	})
	// A started worker whose identity was never persisted still has an exact
	// child Wait. Closure policy, not the store, decides whether it closes.
	t.Run("cooperative-unqualified", func(t *testing.T) {
		assertUnqualifiedLifetimeWorkerWait(t, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, observedAt)
	})
	t.Run("cooperative-not-started", func(t *testing.T) {
		workerStore := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
		if worker != nil || workerDigest != "" {
			t.Fatal("not-started fixture unexpectedly persisted a worker")
		}
		first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			Result: lifetimerecord.LifetimeWorkerWaitNotStarted, ObservedAt: observedAt,
		})
		testassert.Must(t, err)
		if !lifetimerecord.LifetimeWorkerWaitProvesNotStarted(first) {
			t.Fatalf("worker disposition = %+v, want not-started", first)
		}
		read, err := td.ReadLifetimeWorkerWait()
		testassert.Must(t, err)
		if !reflect.DeepEqual(first, read) {
			t.Fatalf("not-started read changed winner: first=%+v read=%+v", first, read)
		}
	})

	for _, test := range []struct {
		name     string
		result   lifetimerecord.LifetimeWorkerWaitResult
		exitCode *int
	}{
		{name: "success", result: lifetimerecord.LifetimeWorkerWaitSuccess, exitCode: new(0)},
		{name: "exit-error", result: lifetimerecord.LifetimeWorkerWaitExitError, exitCode: new(-1)},
		{name: "wait-error", result: lifetimerecord.LifetimeWorkerWaitError},
	} {
		t.Run("qualified-"+test.name, func(t *testing.T) {
			assertQualifiedLifetimeWorkerWait(t, observedAt, test.result, test.exitCode)
		})
	}
}

func assertUnqualifiedLifetimeWorkerWait(t *testing.T, scopeKind, assurance string, observedAt time.Time) {
	t.Helper()
	workerStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, scopeKind, assurance, false)
	if worker != nil || workerDigest != "" {
		t.Fatalf("%s fixture unexpectedly persisted a worker", assurance)
	}
	first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 701, Result: lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode: new(0), ObservedAt: observedAt,
	})
	testassert.Must(t, err)
	if lifetimerecord.LifetimeWorkerWaitIsQualified(first) || first.WorkerSHA256 != "" {
		t.Fatalf("%s wait unexpectedly qualified: %+v", assurance, first)
	}
	if first.ObservedAt != observedAt.Format(time.RFC3339Nano) {
		t.Fatalf("observed timestamp = %q, want %q", first.ObservedAt, observedAt.Format(time.RFC3339Nano))
	}
	read, err := td.ReadLifetimeWorkerWait()
	testassert.Must(t, err)
	if !reflect.DeepEqual(first, read) {
		t.Fatalf("unqualified wait read changed winner: first=%+v read=%+v", first, read)
	}
}

func assertQualifiedLifetimeWorkerWait(t *testing.T, observedAt time.Time, result lifetimerecord.LifetimeWorkerWaitResult, exitCode *int) {
	t.Helper()
	workerStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
	if worker == nil || workerDigest == "" {
		t.Fatal("qualified fixture did not persist a worker")
	}
	first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: worker.PID, Result: result,
		ExitCode: exitCode, ObservedAt: observedAt,
	})
	testassert.Must(t, err)
	if !lifetimerecord.LifetimeWorkerWaitIsQualified(first) || first.WorkerSHA256 != workerDigest {
		t.Fatalf("qualified wait binding = %+v, want worker %q", first, workerDigest)
	}
	read, err := td.ReadLifetimeWorkerWait()
	testassert.Must(t, err)
	if !reflect.DeepEqual(first, read) {
		t.Fatalf("qualified wait read changed winner: first=%+v read=%+v", first, read)
	}
}

func TestLifetimeWorkerWaitRejectsWrongIdentity(t *testing.T) {
	t.Run("wrong-worker-digest", func(t *testing.T) {
		workerStore := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		worker, _ := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		_, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: taskdigest.ComputeSHA256([]byte("other-worker")),
			ChildPID:     worker.PID,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     new(0),
		})
		if !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("wrong worker digest error = %v, want identity mismatch", err)
		}
	})

	t.Run("wrong-pid", func(t *testing.T) {
		workerStore := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		_, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: workerDigest,
			ChildPID:     worker.PID + 1,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     new(0),
		})
		if !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("wrong worker PID error = %v, want identity mismatch", err)
		}
	})

	t.Run("wrong-registration", func(t *testing.T) {
		workerStore := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		_, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: workerDigest,
			ChildPID:     worker.PID,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     new(0),
		})
		testassert.Must(t, err)
		path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)
		data, err := os.ReadFile(path)
		testassert.Must(t, err)
		var record lifetimerecord.LifetimeWorkerWaitRecord
		testassert.Must(t, controlrecord.DecodeStrict(data, &record))
		record.RegistrationSHA256 = taskdigest.ComputeSHA256([]byte("other-registration"))
		data, err = controlrecord.MarshalCanonical(record)
		testassert.Must(t, err)
		testassert.Must(t, os.WriteFile(path, data, 0o600))
		if _, err = td.ReadLifetimeWorkerWait(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("wrong registration read error = %v, want identity mismatch", err)
		}
	})
}

func TestLifetimeWorkerWaitCreateOnceRejectsConflictsAndMalformedWinner(t *testing.T) {
	workerStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
	first, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     new(0),
		ObservedAt:   time.Date(2026, time.October, 11, 11, 31, 0, 0, time.UTC),
	})
	testassert.Must(t, err)
	replay, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     new(0),
		ObservedAt:   time.Date(2026, time.October, 11, 12, 31, 0, 0, time.UTC),
	})
	testassert.Must(t, err)
	if !reflect.DeepEqual(first, replay) {
		t.Fatalf("exact replay changed winner: first=%+v replay=%+v", first, replay)
	}
	// A conflicting candidate never replaces the durable winner: the writer
	// returns that winner with the typed conflict (#253).
	conflictWinner, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitExitError,
		ExitCode:     new(-1),
	})
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, task.ErrInvariantFault) || !reflect.DeepEqual(conflictWinner, first) {
		t.Fatalf("conflicting wait = %+v, %v; want the unchanged winner with a typed conflict", conflictWinner, err)
	}

	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)
	data, err := os.ReadFile(path)
	testassert.Must(t, err)
	var malformed lifetimerecord.LifetimeWorkerWaitRecord
	testassert.Must(t, controlrecord.DecodeStrict(data, &malformed))
	malformed.Result = "not-a-result"
	data, err = controlrecord.MarshalCanonical(malformed)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = td.ReadLifetimeWorkerWait(); !errors.Is(err, taskfault.ErrInvalidEnum) {
		t.Fatalf("malformed wait read error = %v, want invalid enum", err)
	}
}

func TestLifetimeWorkerWaitAndRegistrationReplayReacknowledgeDurability(t *testing.T) {
	t.Run("existing-registration", func(t *testing.T) {
		store := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
		deadline := time.Date(2026, time.October, 11, 12, 0, 0, 0, time.UTC)
		intent := lifetimefacts.LifetimeIntentFacts{
			ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
			Assurance: lifetimerecord.LifetimeAssuranceExact,
			ScopePlan: "cgroup-plan-replay",
			BootID:    "boot-replay",
			Deadline:  deadline,
		}
		facts := lifetimefacts.LifetimeRegistrationFacts{
			ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
			Assurance: lifetimerecord.LifetimeAssuranceExact,
			ScopeID:   "/sys/fs/cgroup/replay",
			BootID:    "boot-replay",
			Deadline:  deadline,
		}
		lifetimefixture.Intent(t, td, intent)
		lifetimefixture.Registration(t, td, facts)
		fault := stagefixture.Track(lifetimepath.RegistrationName, "post-link")
		store.SetFaultInjector(fault)
		if _, err := td.RecordLifetimeRegistration(facts); !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("existing registration replay error = %v, want uncertain durability", err)
		}
		if !slices.Contains(fault.Events(), "post-link:"+lifetimepath.RegistrationName) {
			t.Fatalf("existing registration replay omitted post-link acknowledgement: %v", fault.Events())
		}
		store.SetFaultInjector(nil)
		lifetimefixture.Registration(t, td, facts)
	})

	t.Run("wait-post-link", func(t *testing.T) {
		workerStore := storefixture.Open(t, taskdir.InitStore)
		td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
		worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, true)
		observedAt := time.Date(2026, time.October, 11, 11, 32, 0, 0, time.UTC)
		facts := lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: workerDigest,
			ChildPID:     worker.PID,
			Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
			ExitCode:     new(0),
			ObservedAt:   observedAt,
		}
		fault := stagefixture.Track(lifetimepath.WorkerWaitName, "post-link")
		workerStore.SetFaultInjector(fault)
		if _, err := td.RecordLifetimeWorkerWait(facts); !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("wait post-link error = %v, want uncertain durability", err)
		}
		if _, err := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)); err != nil {
			t.Fatalf("wait winner disappeared after ambiguous publication: %v", err)
		}
		workerStore.SetFaultInjector(nil)
		replayed, err := td.RecordLifetimeWorkerWait(facts)
		testassert.Must(t, err)
		if replayed.ObservedAt != observedAt.Format(time.RFC3339Nano) {
			t.Fatalf("wait replay changed timestamp: got=%q want=%q", replayed.ObservedAt, observedAt.Format(time.RFC3339Nano))
		}
	})
}
