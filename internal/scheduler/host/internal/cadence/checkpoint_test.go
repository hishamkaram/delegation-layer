package cadence_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/cadence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/jonboulle/clockwork"
	"golang.org/x/sys/unix"
)

type fixture struct {
	store   *taskdir.Store
	journal *taskdir.ControlDir
	clock   *clockwork.FakeClock
	script  *retentionfixture.ScriptedRetention
}

func checkpointFixture(t *testing.T) fixture {
	t.Helper()
	store := statefixture.StateStore(t)
	h, err := host.AcquireHostLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := h.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	dir, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := dir.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return fixture{store, dir, clockwork.NewFakeClock(), retentionfixture.NewScriptedRetention()}
}

func (f fixture) start(t *testing.T, owner maintenance.Owner, save bool) cadence.Loop {
	t.Helper()
	return cadence.New(f.session(t, owner, save, f.script.Config()), f.clock, nil)
}

func (f fixture) session(t *testing.T, owner maintenance.Owner, save bool, config hostretention.Config) *maintenance.Session {
	t.Helper()
	owner.RootID = f.store.RootID
	req := hostretention.Request{OlderThan: "30d", Save: save, Configure: func(string, time.Duration) hostretention.Config { return config }}
	s, err := maintenance.Prepare(t.Context(), f.journal, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func join(t *testing.T, l *cadence.Loop) {
	t.Helper()
	l.StopScheduling()
	if ch := l.Results(); ch != nil {
		l.Finish(hostgate.Receive(t, ch))
	}
}

func handoff(t *testing.T, loop *cadence.Loop) {
	t.Helper()
	join(t, loop)
	if err := loop.Transfer(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestWallRollbackKeepsLocalFinishConservative(t *testing.T) {
	for _, saved := range []bool{false, true} {
		f := checkpointFixture(t)
		loop := f.start(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, saved)
		t.Cleanup(func() { join(t, &loop) })
		started := f.clock.Now().UTC()
		loop.Start(t.Context())
		hostgate.Receive(t, f.script.Started)
		f.clock.Advance(-time.Hour)
		f.script.Results <- hostretention.Run{Outcome: hostretention.Completed}
		loop.Finish(hostgate.Receive(t, loop.Results()))
		st := loop.Status()
		if !hostretention.ValidObservation(st) || st.State != hostretention.Idle || st.NextDueAt == nil || !st.NextDueAt.Equal(started.Add(24*time.Hour)) {
			t.Errorf("saved=%t lost a proven finish on rollback: %+v", saved, st)
		}
	}
}

func requireRestored(t *testing.T, st hostretention.Status, outcome, reason string, finish time.Time) {
	t.Helper()
	if st.LastRun == nil || st.LastRun.Outcome != outcome || !hostretention.ValidObservation(st) {
		t.Fatalf("lost %s observation: %+v", outcome, st)
	}
	if outcome == hostretention.Fault {
		if st.State != hostretention.Paused || st.NextDueAt != nil || st.Reason != reason {
			t.Fatalf("lost paused fault: %+v", st)
		}
	} else if st.NextDueAt == nil || !st.NextDueAt.Equal(finish.Add(24*time.Hour)) {
		t.Fatalf("lost deadline: %+v", st)
	}
}

func TestHandoffRestoresTemporaryCheckpointOnlyForSameSession(t *testing.T) {
	for _, outcome := range []string{hostretention.Completed, hostretention.Fault, hostretention.Interrupted} {
		t.Run(outcome, func(t *testing.T) {
			f := checkpointFixture(t)
			epoch := strings.Repeat("a", 32)
			loop := f.start(t, maintenance.Owner{Epoch: epoch}, false)
			t.Cleanup(func() { join(t, &loop) })
			loop.Start(t.Context())
			hostgate.Receive(t, f.script.Started)
			result := hostretention.Run{Outcome: outcome}
			if outcome == hostretention.Fault {
				result.ReasonCode, result.NextAction = "evidence_fault", "stop_and_report"
			}
			f.script.Results <- result
			loop.Finish(hostgate.Receive(t, loop.Results()))
			finish := f.clock.Now()
			handoff(t, &loop)
			for _, letter := range []string{"b", "c"} {
				replay := f.start(t, maintenance.Owner{Epoch: strings.Repeat(letter, 32), Prior: epoch, Operation: "upgrade-v1:" + strings.Repeat("9", 32), Source: hostretention.Temporary}, false)
				requireRestored(t, replay.Status(), outcome, "evidence_fault", finish)
				handoff(t, &replay)
			}
			fresh := f.start(t, maintenance.Owner{Epoch: strings.Repeat("d", 32)}, false)
			if st := fresh.Status(); st.LastRun != nil || st.NextDueAt != nil || st.State != hostretention.Idle {
				t.Fatalf("ordinary temporary start inherited earlier run: %+v", st)
			}
		})
	}
}

func TestLostHandoffPausesEvenWithAConfirmedFutureDeadline(t *testing.T) {
	f := checkpointFixture(t)
	loop := f.preflight(t, true, hostretention.Skipped)
	t.Cleanup(func() { join(t, &loop) })
	loop.Start(t.Context())
	loop.Finish(hostgate.Receive(t, loop.Results()))
	finish := f.clock.Now()
	requireRestored(t, loop.Status(), hostretention.Skipped, "", finish)
	// Lose the session before its final disposition reaches storage.
	loop.StopScheduling()
	owner := maintenance.Owner{Prior: strings.Repeat("a", 32), Operation: "upgrade-v1:" + strings.Repeat("9", 32), Source: hostretention.Saved}
	for _, letter := range []string{"b", "c"} {
		owner.Epoch = strings.Repeat(letter, 32)
		replay := f.start(t, owner, false)
		t.Cleanup(func() { join(t, &replay) })
		replay.Start(t.Context())
		st := replay.Status()
		if !hostretention.ValidObservation(st) || st.State != hostretention.Paused || st.Reason != "retention_upgrade_unverified" ||
			st.NextAction != "stop_and_report" || st.NextDueAt != nil || st.LastRun == nil || st.LastRun.Outcome != hostretention.Skipped ||
			!st.LastRun.FinishedAt.Equal(finish) || replay.Ticks() != nil || replay.Results() != nil {
			t.Fatalf("unverified handoff authorized maintenance or lost prior progress: %+v", st)
		}
		f.clock.Advance(3 * 24 * time.Hour)
	}
	fresh := f.start(t, maintenance.Owner{Epoch: strings.Repeat("d", 32)}, true)
	requireRestored(t, fresh.Status(), hostretention.Skipped, "", finish)
}

func TestFailedHandoffCannotReuseAnEarlierJoinedSession(t *testing.T) {
	f := checkpointFixture(t)
	loop := f.start(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, false)
	handoff(t, &loop)
	owner := maintenance.Owner{Epoch: strings.Repeat("b", 32), Prior: strings.Repeat("a", 32), Operation: "upgrade-v1:" + strings.Repeat("9", 32), Source: hostretention.Temporary}
	replacement := f.start(t, owner, false)
	if st := replacement.Status(); st.State != hostretention.Idle || st.LastRun != nil {
		t.Fatalf("joined predecessor should allow a fresh run: %+v", st)
	}
	replacement.StopScheduling()
	fail := &stageCheck{onStage: func() error { return os.ErrPermission }}
	f.store.SetFaultInjector(fail)
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	err := replacement.Transfer(t.Context())
	var problem *controlfact.ControlFactError
	if !errors.As(err, &problem) || problem.ReasonCode != "retention_policy_write_unconfirmed" || !errors.Is(err, os.ErrPermission) || fail.count != 1 {
		t.Fatalf("missing handoff failure or repeated write: %v, stages=%d", err, fail.count)
	}
	f.store.SetFaultInjector(nil)
	owner.Epoch = strings.Repeat("c", 32)
	replay := f.start(t, owner, false)
	t.Cleanup(func() { join(t, &replay) })
	replay.Start(t.Context())
	if st := replay.Status(); !hostretention.ValidObservation(st) || st.State != hostretention.Paused || st.Reason != "retention_upgrade_unverified" ||
		st.LastRun != nil || replay.Results() != nil {
		t.Fatalf("replay reused an earlier session's joined state: %+v", st)
	}
}

type cancelBeforeStage struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
	err    error
}

func (f *cancelBeforeStage) OnBeforeStageCreate(_, dest string) error {
	if filepath.Base(dest) == taskdir.SchedulerRetentionName {
		f.cancel()
		return f.err
	}
	return nil
}

// A failed proof can wrap cancellation as its only leaf. Neither this nor
// a separately joined I/O failure proves that cancellation was clean.
type failedProofError struct{}

func (failedProofError) Unwrap() error     { return context.Canceled }
func (failedProofError) Is(err error) bool { return err == prooferr.ErrUncertainDurability }
func (failedProofError) Error() string     { return "unconfirmed checkpoint" }

func TestBeginRequiresPositiveEvidenceOfCleanCancellation(t *testing.T) {
	for _, failure := range []error{failedProofError{}, errors.Join(context.Canceled, os.ErrPermission)} {
		f := checkpointFixture(t)
		session := f.session(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, true, f.script.Config())
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		f.store.SetFaultInjector(&cancelBeforeStage{cancel: cancel, err: failure})
		t.Cleanup(func() { f.store.SetFaultInjector(nil) })
		err := session.Begin(ctx, f.clock.Now())
		var problem *controlfact.ControlFactError
		if !errors.As(err, &problem) || problem.ReasonCode != "retention_start_unconfirmed" || prooferr.ContextInterruptionOnly(err) || !errors.Is(err, failure) {
			t.Errorf("lost storage fault %v under cancellation: %v", failure, err)
		}
	}
}

func TestCancelBeforeStageIsAnInterruptionNotAnAmbiguousStart(t *testing.T) {
	f := checkpointFixture(t)
	loop := f.start(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.store.SetFaultInjector(&cancelBeforeStage{cancel: cancel})
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	t.Cleanup(func() { join(t, &loop) })
	loop.Start(ctx)
	loop.Finish(hostgate.Receive(t, loop.Results()))
	if st := loop.Status(); st.State == hostretention.Paused || st.LastRun == nil || st.LastRun.Outcome != hostretention.Interrupted || len(f.script.Started) > 0 {
		t.Fatalf("wrong pre-write cancellation: %+v", st)
	}
}

func TestBusyObservationCannotWaitForExclusiveMaintenance(t *testing.T) {
	f := checkpointFixture(t)
	loop := f.preflight(t, true, hostretention.Skipped)
	t.Cleanup(func() { join(t, &loop) })
	lease, err := filelease.OpenLockFile(filepath.Join(f.store.Root, ".maintenance.lock"), filelease.LockLevelMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lease.LockEX(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Unlock(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	loop.Start(ctx)
	loop.Finish(hostgate.Receive(t, loop.Results()))
	st := loop.Status()
	if ctx.Err() != nil || !hostretention.ValidObservation(st) || st.LastRun == nil || st.LastRun.ReasonCode != "retention_busy" || st.LastRun.Outcome != hostretention.Skipped || st.State != hostretention.Paused || st.NextDueAt != nil || st.Reason != "retention_observation_unconfirmed" {
		t.Fatalf("busy observation lost or queued behind maintenance: %+v ctx=%v", st, ctx.Err())
	}
}

func (f fixture) preflight(t *testing.T, save bool, outcome string) cadence.Loop {
	t.Helper()
	config := f.script.Config()
	config.Run = func(_ context.Context, callback func(context.Context) error) hostretention.Run {
		if callback == nil {
			t.Error("missing before-apply callback")
		}
		switch outcome {
		case hostretention.Skipped:
			return hostretention.Run{Outcome: outcome, ReasonCode: "retention_busy"}
		case hostretention.Fault:
			return hostretention.Run{Outcome: outcome, ReasonCode: "probe_failed", NextAction: "stop_and_report"}
		default:
			return hostretention.Run{Outcome: outcome}
		}
	}
	return cadence.New(f.session(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, save, config), f.clock, nil)
}

type stageCheck struct {
	faultfixture.BaseFaultInjector
	count   int
	onStage func() error
}

func (s *stageCheck) OnStageBarrier(dest string) error {
	if filepath.Base(dest) == taskdir.SchedulerRetentionName {
		s.count++
		if s.onStage != nil {
			return s.onStage()
		}
	}
	return nil
}

func TestPreflightRecordsOneObservationWithoutActivation(t *testing.T) {
	for _, outcome := range []string{hostretention.Skipped, hostretention.Interrupted, hostretention.Fault} {
		for _, saved := range []bool{true, false} {
			f := checkpointFixture(t)
			loop := f.preflight(t, saved, outcome)
			check := &stageCheck{}
			f.store.SetFaultInjector(check)
			t.Cleanup(func() { f.store.SetFaultInjector(nil) })
			t.Cleanup(func() { join(t, &loop) })
			loop.Start(t.Context())
			loop.Finish(hostgate.Receive(t, loop.Results()))
			if st := loop.Status(); check.count != 1 || !hostretention.ValidObservation(st) || st.LastRun == nil || st.LastRun.Outcome != outcome {
				t.Errorf("saved=%t %s stages=%d observation=%+v", saved, outcome, check.count, st)
				continue
			}
			handoff(t, &loop)
			owner := maintenance.Owner{Epoch: strings.Repeat("b", 32), Prior: strings.Repeat("a", 32), Source: loop.Status().Source, Operation: "upgrade-v1:" + strings.Repeat("9", 32)}
			restart := f.start(t, owner, false)
			requireRestored(t, restart.Status(), outcome, "probe_failed", f.clock.Now())
		}
	}
}

func TestTemporaryUnconfirmedStartSurvivesLoginWithoutGrantingOrdinaryAuthority(t *testing.T) {
	f := checkpointFixture(t)
	epoch := strings.Repeat("a", 32)
	session := f.session(t, maintenance.Owner{Epoch: epoch}, false, f.script.Config())
	if err := session.Begin(t.Context(), f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	for _, letter := range []string{"b", "c"} {
		loop := f.start(t, maintenance.Owner{Epoch: strings.Repeat(letter, 32), Prior: epoch, Source: hostretention.Temporary, Operation: "upgrade-v1:" + strings.Repeat("9", 32)}, false)
		loop.Start(t.Context())
		t.Cleanup(func() { join(t, &loop) })
		if st := loop.Status(); !hostretention.ValidObservation(st) || st.State != hostretention.Paused || st.Reason != "retention_finish_unconfirmed" || st.NextDueAt != nil || st.LastRun != nil {
			t.Fatalf("lost unconfirmed start: %+v", st)
		}
	}
	session, err := maintenance.Prepare(t.Context(), f.journal, maintenance.Owner{RootID: f.store.RootID, Epoch: strings.Repeat("d", 32)}, hostretention.Request{})
	if err != nil || session.Source != hostretention.Off || session.Config.Enabled() {
		t.Fatalf("session granted startup: %+v %v", session, err)
	}
}

func TestCheckpointFaultAfterStagingIsNeverCleanCancellation(t *testing.T) {
	for _, failure := range []error{context.Canceled, errors.Join(context.Canceled, os.ErrPermission)} {
		f := checkpointFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		config := f.script.Config()
		config.Run = func(ctx context.Context, callback func(context.Context) error) hostretention.Run {
			err := callback(ctx)
			var problem *controlfact.ControlFactError
			if !errors.As(err, &problem) || problem.ReasonCode != "retention_start_unconfirmed" || !errors.Is(err, context.Canceled) || prooferr.ContextInterruptionOnly(err) || errors.Is(failure, os.ErrPermission) != errors.Is(err, os.ErrPermission) {
				t.Errorf("lost ambiguous start or joined fault: %v", err)
			}
			return hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "retention_start_unconfirmed"}
		}
		session := f.session(t, maintenance.Owner{Epoch: strings.Repeat("a", 32)}, false, config)
		loop := cadence.New(session, f.clock, nil)
		f.store.SetFaultInjector(&stageCheck{onStage: func() error { cancel(); return failure }})
		t.Cleanup(func() { f.store.SetFaultInjector(nil) })
		t.Cleanup(func() { join(t, &loop) })
		loop.Start(ctx)
		loop.Finish(hostgate.Receive(t, loop.Results()))
		if st := loop.Status(); !hostretention.ValidObservation(st) || st.State != hostretention.Paused || st.Reason != "retention_start_unconfirmed" || st.NextAction != "review_retirement_evidence" || st.NextDueAt != nil {
			t.Fatalf("unconfirmed activation treated as clean cancellation: %+v", st)
		}
	}
}

// Trigger cancellation on the attempted acquisition, leaving the real EX
// holder in place until the callback returns. The next stage must belong to
// the interruption observation and never to a successful activation.
type cancelBeginWait struct {
	stageCheck
	path   string
	cancel context.CancelFunc
	fired  bool
}

func (*cancelBeginWait) OnLockFileBarrier(string) error      { return nil }
func (*cancelBeginWait) OnLockParentDirBarrier(string) error { return nil }
func (c *cancelBeginWait) OnFlock(path string, operation int) error {
	if path == c.path && operation&unix.LOCK_UN == 0 && !c.fired {
		c.fired = true
		c.cancel()
	}
	return nil
}

func TestCanceledActivationWaitPersistsOnlyInterruption(t *testing.T) {
	t.Run("maintenance", func(t *testing.T) {
		testCanceledActivationWait(t, ".maintenance.lock", filelease.LockLevelMaintenance)
	})
	t.Run("operation", func(t *testing.T) {
		testCanceledActivationWait(t, filepath.Join("scheduler-host", ".operation.lock"), filelease.LockLevelAdmission)
	})
}

func testCanceledActivationWait(t *testing.T, relative string, level filelease.LockLevel) {
	t.Helper()
	f := checkpointFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	hook := &cancelBeginWait{path: filepath.Join(f.store.Root, relative), cancel: cancel}
	held, err := filelease.OpenLockFile(hook.path, level)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := held.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	config := f.script.Config()
	var beginErr error
	config.Run = func(runCtx context.Context, beforeApply func(context.Context) error) hostretention.Run {
		beginErr = beforeApply(runCtx)
		if releaseErr := held.Unlock(); releaseErr != nil {
			t.Error(releaseErr)
		}
		if hook.count != 0 || beginErr == nil {
			t.Errorf("canceled activation staged a write: %d %v", hook.count, beginErr)
		}
		if !prooferr.ContextInterruptionOnly(beginErr) {
			return hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "checkpoint_failed"}
		}
		return hostretention.Run{Outcome: hostretention.Interrupted}
	}
	epoch := strings.Repeat("a", 32)
	session := f.session(t, maintenance.Owner{Epoch: epoch}, true, config)
	loop := cadence.New(session, f.clock, nil)
	if err = held.LockEX(ctx); err != nil {
		t.Fatal(err)
	}
	f.store.SetFaultInjector(hook)
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	t.Cleanup(func() { join(t, &loop) })
	loop.Start(ctx)
	loop.Finish(hostgate.Receive(t, loop.Results()))
	if !hook.fired || !errors.Is(beginErr, context.Canceled) {
		t.Fatalf("missed cancellation: hook=%t err=%v", hook.fired, beginErr)
	}
	if !prooferr.ContextInterruptionOnly(beginErr) || hook.count != 1 {
		t.Fatalf("expected a clean wait interruption and one observation: %v stages=%d status=%+v", beginErr, hook.count, loop.Status())
	}
	requireRestored(t, loop.Status(), hostretention.Interrupted, "", f.clock.Now())
	handoff(t, &loop)
	restart := f.start(t, maintenance.Owner{Epoch: strings.Repeat("b", 32), Prior: epoch, Operation: "upgrade-v1:" + strings.Repeat("9", 32), Source: hostretention.Saved}, false)
	requireRestored(t, restart.Status(), hostretention.Interrupted, "", f.clock.Now())
}
