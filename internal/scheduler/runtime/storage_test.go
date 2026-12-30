package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/mutationfixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSchedulerReleaseReadbackPreservesImmutableWinner(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "matching", true: "conflicting"}[conflict], func(t *testing.T) {
			store := storefixture.Database(t)
			created := testclock.Instant("2026-01-01T00:00:00Z")
			storefixture.Create(t, store, 1, created)
			prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
			clock := testclock.New(created.Add(90 * time.Second))
			state := absent(clock.Now())
			state.Release.Kind = scheduleoccurrence.ReleaseClosed
			state.Release.Ref = strings.Repeat("a", 64)
			winner := *state.Release
			if conflict {
				winner.Ref = strings.Repeat("b", 64)
			}
			calls := 0
			wrapped := mutationfixture.Store{Store: store, OnRelease: func(ctx context.Context, candidate scheduleoccurrence.OccurrenceRelease) error {
				calls++
				candidate.Release = winner
				if err := store.Release(ctx, candidate); err != nil {
					return err
				}
				if conflict {
					return contract.ErrConflict
				}
				return errors.New("lost release acknowledgement")
			}}
			l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock})
			if err := l.finish(ctx, taskResult{occurrence: prior, state: state}); err != nil {
				t.Fatal(err)
			}
			stored, err := store.GetOccurrence(ctx, prior.TaskID)
			if err != nil || stored.Release == nil || stored.Release.Ref != winner.Ref || calls != 1 {
				t.Fatalf("winner=%+v calls=%d error=%v", stored, calls, err)
			}
		})
	}
}

func TestSchedulerAbsentReleaseRetriesCapturedCandidate(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	var candidates []scheduleoccurrence.OccurrenceRelease
	wrapped := mutationfixture.Store{Store: store, OnRelease: func(ctx context.Context, candidate scheduleoccurrence.OccurrenceRelease) error {
		candidates = append(candidates, candidate)
		if len(candidates) == 1 {
			clock.Set(clock.Now().Add(time.Second))
			return errors.New("uncommitted release")
		}
		return store.Release(ctx, candidate)
	}}
	l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock})
	if err := l.finish(ctx, taskResult{occurrence: prior, state: absent(clock.Now())}); err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 2 {
		t.Fatalf("release retry count: %+v", candidates)
	}
	left, right := candidates[0], candidates[1]
	if left.TaskID != right.TaskID || left.Release.Kind != right.Release.Kind || left.Release.Ref != right.Release.Ref || !left.Release.ReleasedAt.Equal(right.Release.ReleasedAt) {
		t.Fatalf("release candidate changed after readback: %+v", candidates)
	}
}

func TestSchedulerObservationReadbackRespectsNewerStoreCache(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	calls := 0
	winner := pending(clock.Now().Add(time.Second), task.AdmissionAdmitted).Observation
	wrapped := mutationfixture.Store{Store: store, OnObservation: func(ctx context.Context, candidate scheduleoccurrence.OccurrenceObservation) error {
		calls++
		candidate.Observation = winner
		if err := store.RecordObservation(ctx, candidate); err != nil {
			return err
		}
		return errors.New("lost observation acknowledgement")
	}}
	l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock})
	if err := l.finish(ctx, taskResult{occurrence: prior, state: pending(clock.Now(), task.AdmissionUnknown)}); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetOccurrence(ctx, prior.TaskID)
	if err != nil || stored.Observation == nil || stored.Observation.Admission != task.AdmissionAdmitted || calls != 1 {
		t.Fatalf("observation winner=%+v calls=%d %v", stored, calls, err)
	}
}

func TestSchedulerSkipPauseRaceAndJoinedStorageFault(t *testing.T) {
	for _, storageFault := range []bool{false, true} {
		t.Run(map[bool]string{false: "pause", true: "joined_fault"}[storageFault], func(t *testing.T) {
			store := storefixture.Database(t)
			created := testclock.Instant("2026-01-01T00:00:00Z")
			storefixture.Create(t, store, 1, created)
			clock := testclock.New(created.Add(time.Minute))
			fault := errors.New("storage fault")
			wrapped := mutationfixture.Store{Store: store, OnSkip: func(ctx context.Context, skip contract.Skip) error {
				if err := store.ChangeState(ctx, contract.StateChange{ScheduleID: skip.ScheduleID, From: contract.StateEnabled, To: contract.StatePaused}); err != nil {
					return err
				}
				if storageFault {
					return errors.Join(contract.ErrConflict, fault)
				}
				return store.RecordSkip(ctx, skip)
			}}
			l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock, Tasks: blockedTasks(t.Context(), make(chan DispatchRequest, 4))})
			err := l.scan(ctx)
			if storageFault {
				if !errors.Is(err, fault) {
					t.Fatalf("joined storage fault hidden: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(storefixture.History(t, store, storefixture.ID(1))) != 0 {
				t.Fatal("skip advanced a paused schedule")
			}
		})
	}
}

func TestSchedulerInvariantFaultRemainsFatalAfterMatchingReadback(t *testing.T) {
	store := storefixture.Database(t)
	created := testclock.Instant("2026-01-01T00:00:00Z")
	storefixture.Create(t, store, 1, created)
	prior := storefixture.ClaimPrior(t, store, 1, 90, created, created.Add(time.Minute))
	clock := testclock.New(created.Add(90 * time.Second))
	wrapped := mutationfixture.Store{Store: store, OnObservation: func(ctx context.Context, candidate scheduleoccurrence.OccurrenceObservation) error {
		if err := store.RecordObservation(ctx, candidate); err != nil {
			return err
		}
		return task.ErrInvariantFault
	}}
	l, ctx := testLoop(t, Config{Store: wrapped, Clock: clock})
	err := l.finish(ctx, taskResult{occurrence: prior, state: pending(clock.Now(), task.AdmissionUnknown)})
	if !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("invariant fault hidden by matching cache: %v", err)
	}
	l.config.Store = mutationfixture.Store{Store: store, OnRelease: func(ctx context.Context, candidate scheduleoccurrence.OccurrenceRelease) error {
		if releaseErr := store.Release(ctx, candidate); releaseErr != nil {
			return releaseErr
		}
		return task.ErrInvariantFault
	}}
	err = l.finish(ctx, taskResult{occurrence: prior, state: absent(clock.Now())})
	if !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("invariant fault hidden by matching release: %v", err)
	}
}

// A stop ends the readback too, so the readback alone cannot tell a cancelled
// write from one that failed. Only the failed write must survive the stop.
func TestSchedulerStopDuringReadbackKeepsTheWriteFault(t *testing.T) {
	created := testclock.Instant("2026-01-01T00:00:00Z")
	due := created.Add(time.Minute)
	type run func(t *testing.T, ctx context.Context, store contract.Store, prior scheduleoccurrence.Occurrence, write func() error) error
	// Each operation stops the scheduler at one write, which returns write().
	operations := map[string]struct {
		claimed bool
		run     run
	}{
		"claim": {run: func(t *testing.T, ctx context.Context, store contract.Store, _ scheduleoccurrence.Occurrence, write func() error) error {
			clock := testclock.New(created.Add(30 * time.Second))
			l, _ := testLoop(t, Config{Clock: clock, Store: mutationfixture.Store{Store: store, OnClaim: func(context.Context, scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
				return scheduleoccurrence.ClaimResult{Outcome: scheduleoccurrence.ClaimUnknown}, write()
			}}})
			clock.Set(due)
			return l.scan(ctx)
		}},
		"skip": {run: func(t *testing.T, ctx context.Context, store contract.Store, _ scheduleoccurrence.Occurrence, write func() error) error {
			l, _ := testLoop(t, Config{Clock: testclock.New(due), Store: mutationfixture.Store{Store: store, OnSkip: func(context.Context, contract.Skip) error { return write() }}})
			return l.scan(ctx)
		}},
		"observation": {claimed: true, run: func(t *testing.T, ctx context.Context, store contract.Store, prior scheduleoccurrence.Occurrence, write func() error) error {
			l, _ := testLoop(t, Config{Clock: testclock.New(due), Store: mutationfixture.Store{Store: store, OnObservation: func(context.Context, scheduleoccurrence.OccurrenceObservation) error { return write() }}})
			return l.finish(ctx, taskResult{occurrence: prior, state: pending(due, task.AdmissionUnknown)})
		}},
		"release": {claimed: true, run: func(t *testing.T, ctx context.Context, store contract.Store, prior scheduleoccurrence.Occurrence, write func() error) error {
			l, _ := testLoop(t, Config{Clock: testclock.New(due), Store: mutationfixture.Store{Store: store, OnRelease: func(context.Context, scheduleoccurrence.OccurrenceRelease) error { return write() }}})
			return l.finish(ctx, taskResult{occurrence: prior, state: absent(due)})
		}},
	}
	fault := errors.New("scheduler commit outcome is unknown")
	for name, operation := range operations {
		for _, writeErr := range []error{fault, context.Canceled, contract.ErrConflict} {
			t.Run(name+"/"+writeErr.Error(), func(t *testing.T) {
				store := storefixture.Database(t)
				storefixture.Create(t, store, 1, created)
				var prior scheduleoccurrence.Occurrence
				if operation.claimed {
					prior = storefixture.ClaimPrior(t, store, 1, 90, created, due)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				writes := 0
				err := operation.run(t, ctx, store, prior, func() error { writes++; cancel(); return writeErr })
				failed := errors.Is(writeErr, fault)
				if writes != 1 || !errors.Is(err, context.Canceled) || errors.Is(err, fault) != failed || runfailure.CancellationOnly(err) == failed {
					t.Fatalf("writes=%d error=%v", writes, err)
				}
			})
		}
	}
}

// stoppedRetry fails each write in turn and stops the scheduler once: inside the
// last write, or after the readback that follows the first one.
type stoppedRetry struct {
	writes []error
	during bool
	stop   context.CancelFunc
	calls  int
}

func (r *stoppedRetry) write() error {
	r.calls++
	if r.calls > len(r.writes) {
		return errors.New("wrote after the stop")
	}
	if r.during && r.calls == len(r.writes) {
		r.stop()
	}
	return r.writes[r.calls-1]
}

func (r *stoppedRetry) afterReadback() {
	if !r.during && r.calls > 0 {
		r.stop()
	}
}

type retriedWrite struct {
	claimed bool
	fail    func(store *mutationfixture.Store, write func() error)
	run     func(l *loop, ctx context.Context, clock *testclock.Clock, prior scheduleoccurrence.Occurrence) error
}

// retriedWrites lists each write the scheduler tries again, with the store hook
// that fails it and the scheduler step that makes it.
func retriedWrites(due time.Time) map[string]retriedWrite {
	return map[string]retriedWrite{
		"claim": {fail: func(store *mutationfixture.Store, write func() error) {
			store.OnClaim = func(context.Context, scheduleoccurrence.Claim) (scheduleoccurrence.ClaimResult, error) {
				return scheduleoccurrence.ClaimResult{Outcome: scheduleoccurrence.ClaimUnknown}, write()
			}
		}, run: func(l *loop, ctx context.Context, clock *testclock.Clock, _ scheduleoccurrence.Occurrence) error {
			clock.Set(due)
			return l.scan(ctx)
		}},
		"observation": {claimed: true, fail: func(store *mutationfixture.Store, write func() error) {
			store.OnObservation = func(context.Context, scheduleoccurrence.OccurrenceObservation) error { return write() }
		}, run: func(l *loop, ctx context.Context, _ *testclock.Clock, prior scheduleoccurrence.Occurrence) error {
			return l.finish(ctx, taskResult{occurrence: prior, state: pending(due, task.AdmissionUnknown)})
		}},
		"release": {claimed: true, fail: func(store *mutationfixture.Store, write func() error) {
			store.OnRelease = func(context.Context, scheduleoccurrence.OccurrenceRelease) error { return write() }
		}, run: func(l *loop, ctx context.Context, _ *testclock.Clock, prior scheduleoccurrence.Occurrence) error {
			return l.finish(ctx, taskResult{occurrence: prior, state: absent(due)})
		}},
	}
}

// The readback shows a failed write is not stored, so the write is tried again.
// A stop that ends that second try must not hide why the first one failed.
func TestSchedulerStopDuringRetryKeepsTheWriteFault(t *testing.T) {
	created := testclock.Instant("2026-01-01T00:00:00Z")
	due := created.Add(time.Minute)
	operations := retriedWrites(due)
	fault := errors.New("disk fault")
	stops := map[string]struct {
		writes []error
		during bool // Stop inside the last write rather than after the readback.
		failed bool
	}{
		"after readback":                  {writes: []error{fault}, failed: true},
		"after readback, cancelled write": {writes: []error{context.Canceled}},
		"during retry":                    {writes: []error{fault, context.Canceled}, during: true, failed: true},
	}
	for name, operation := range operations {
		for moment, stop := range stops {
			t.Run(name+"/"+moment, func(t *testing.T) {
				store := storefixture.Database(t)
				storefixture.Create(t, store, 1, created)
				start := due
				var prior scheduleoccurrence.Occurrence
				if operation.claimed {
					prior = storefixture.ClaimPrior(t, store, 1, 90, created, due)
				} else {
					start = created.Add(30 * time.Second)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				retry := &stoppedRetry{writes: stop.writes, during: stop.during, stop: cancel}
				faulty := mutationfixture.Store{Store: store, AfterReadback: retry.afterReadback}
				operation.fail(&faulty, retry.write)
				clock := testclock.New(start)
				l, _ := testLoop(t, Config{Clock: clock, Store: faulty})
				err := operation.run(l, ctx, clock, prior)
				if retry.calls != len(stop.writes) || !errors.Is(err, context.Canceled) || errors.Is(err, fault) != stop.failed || runfailure.CancellationOnly(err) == stop.failed {
					t.Fatalf("writes=%d error=%v", retry.calls, err)
				}
			})
		}
	}
}

// Two tries can fail for two reasons. The report needs both: the second alone
// would hide what the store did first.
func TestSchedulerRetryReportsBothWriteFaults(t *testing.T) {
	created := testclock.Instant("2026-01-01T00:00:00Z")
	due := created.Add(time.Minute)
	first := errors.New("disk fault")
	for name, operation := range retriedWrites(due) {
		for kind, second := range map[string]error{"fault": errors.New("disk full"), "invariant": task.ErrInvariantFault} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				store := storefixture.Database(t)
				storefixture.Create(t, store, 1, created)
				start := due
				var prior scheduleoccurrence.Occurrence
				if operation.claimed {
					prior = storefixture.ClaimPrior(t, store, 1, 90, created, due)
				} else {
					start = created.Add(30 * time.Second)
				}
				retry := &stoppedRetry{writes: []error{first, second}, stop: func() {}}
				faulty := mutationfixture.Store{Store: store}
				operation.fail(&faulty, retry.write)
				clock := testclock.New(start)
				l, ctx := testLoop(t, Config{Clock: clock, Store: faulty})
				err := operation.run(l, ctx, clock, prior)
				if retry.calls != 2 || !errors.Is(err, first) || !errors.Is(err, second) {
					t.Fatalf("writes=%d error=%v", retry.calls, err)
				}
			})
		}
	}
}
