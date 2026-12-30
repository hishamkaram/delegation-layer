package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/jonboulle/clockwork"
)

func retentionRequest(script *retentionfixture.ScriptedRetention, age string, save bool) hostretention.Request {
	return hostretention.Request{OlderThan: age, Save: save, Configure: func(effective string, duration time.Duration) hostretention.Config {
		config := script.Config()
		config.OlderThan = effective
		if duration <= 0 {
			config.Run = nil
		}
		return config
	}}
}

func retentionObservation(t *testing.T, query hostclient.Query) hostretention.Status {
	t.Helper()
	return eventuallyRetention(t, query, func(hostretention.Status) bool { return true })
}

func TestSavedRetentionPreservesEndTimeAndCoalescesOverdue(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	done := runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	clock.Advance(time.Hour)
	script.Results <- hostretention.Run{Outcome: hostretention.Skipped, ReasonCode: "maintenance_busy"}
	idle := eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Idle })
	due := clock.Now().UTC().Add(24 * time.Hour)
	requireSavedDue(t, idle, due, hostretention.Skipped)
	stopLocal(t, query, done)
	for _, repeat := range []string{"", "30d", "720h"} {
		clock.Advance(time.Hour)
		config.Retention = retentionRequest(script, repeat, repeat != "")
		done = runLocalHost(t, config, clock)
		requireSavedDue(t, retentionObservation(t, query), due, hostretention.Skipped)
		stopLocal(t, query, done)
	}
	clock.Advance(4 * 24 * time.Hour)
	config.Retention = retentionRequest(script, "", false)
	done = runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	after := eventuallyRetention(t, query, func(s hostretention.Status) bool { return s.State == hostretention.Idle })
	requireSavedDue(t, after, clock.Now().UTC().Add(24*time.Hour), hostretention.Completed)
	stopLocal(t, query, done)
	if len(script.Started) != 0 {
		t.Fatal("restart ran extra retention cycles")
	}
}

func requireSavedDue(t *testing.T, st hostretention.Status, when time.Time, outcome string) {
	t.Helper()
	if st.State != hostretention.Idle || st.Source != hostretention.Saved || st.NextDueAt == nil || !st.NextDueAt.Equal(when) || st.LastRun == nil || st.LastRun.Outcome != outcome {
		t.Fatalf("want saved %s due %s, got %+v (%+v)", outcome, when, st, st.LastRun)
	}
}

func TestSavedRetentionFaultSurvivesTemporaryOverrideAndRequiresExplicitRecovery(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	done := runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "evidence_fault", NextAction: "stop_and_report"}
	eventuallyRetention(t, query, func(s hostretention.Status) bool { return s.State == hostretention.Paused })
	stopLocal(t, query, done)
	clock.Advance(3 * 24 * time.Hour)
	config.Retention = retentionRequest(script, "30d", false)
	done = runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	if status := retentionObservation(t, query); status.Source != hostretention.Temporary || status.State != hostretention.Running || status.LastRun != nil {
		t.Fatalf("temporary override inherited the saved fault: %+v", status)
	}
	stopLocal(t, query, done)
	config.Retention = retentionRequest(script, "", false)
	done = runLocalHost(t, config, clock)
	status := retentionObservation(t, query)
	if status.State != hostretention.Paused || status.Source != hostretention.Saved || status.Reason != "evidence_fault" || status.NextAction != "review_and_reenable_retention" || status.NextDueAt != nil {
		t.Fatalf("fault lost on restart: %+v", status)
	}
	stopLocal(t, query, done)
	for _, explicit := range []string{"30d", "12h"} {
		config.Retention = retentionRequest(script, explicit, true)
		done = runLocalHost(t, config, clock)
		hostgate.Receive(t, script.Started)
		if st := retentionObservation(t, query); st.State != hostretention.Running || st.OlderThan != explicit || st.LastRun != nil {
			t.Fatalf("explicit re-enable: %+v", st)
		}
		stopLocal(t, query, done)
	}
	checkDisable(t, config, query, clock)
}

func checkDisable(t *testing.T, config Config, query hostclient.Query, clock clockwork.Clock) {
	t.Helper()
	for _, disable := range []bool{true, false} {
		config.Retention = hostretention.Request{Disable: disable}
		done := runLocalHost(t, config, clock)
		if st := retentionObservation(t, query); st.Source != hostretention.Off || st.State != hostretention.Disabled || st.OlderThan != "" {
			t.Fatalf("disable=%t not retained: %+v", disable, st)
		}
		stopLocal(t, query, done)
	}
}

// The policy publication is followed by a start and, only after the runner
// returns, an end. Refuse a single write to the real production checkpoint.
type checkpointFault struct {
	faultfixture.BaseFaultInjector
	failAt int32
	count  atomic.Int32
}

func (f *checkpointFault) OnStageBarrier(path string) error {
	if filepath.Base(path) == taskdir.SchedulerRetentionName && f.count.Add(1) == f.failAt {
		return errors.New("checkpoint stage refused")
	}
	return nil
}

func TestSavedRetentionCheckpointFaultsPreventUnprovenDeletionOrReplay(t *testing.T) {
	for _, tc := range []struct {
		reason string
		failAt int32
	}{{"retention_start_unconfirmed", 2}, {"retention_finish_unconfirmed", 3}} {
		t.Run(tc.reason, func(t *testing.T) {
			config := testConfig(t, "hold")
			query := queryFor(t, config)
			clock := clockwork.NewFakeClock()
			script := retentionfixture.NewScriptedRetention()
			config.Retention = retentionRequest(script, "30d", true)
			config.Store.SetFaultInjector(&checkpointFault{failAt: tc.failAt})
			done := runLocalHost(t, config, clock)
			if tc.failAt == 3 {
				hostgate.Receive(t, script.Started)
				script.Results <- hostretention.Run{Outcome: hostretention.Completed}
			}
			paused := eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Paused })
			if paused.Reason != tc.reason || paused.NextDueAt != nil || paused.NextAction != "review_retirement_evidence" {
				t.Fatalf("unreported checkpoint failure: %+v", paused)
			}
			stopLocal(t, query, done)
			config.Store.SetFaultInjector(nil)
			if tc.failAt == 3 {
				clock.Advance(3 * 24 * time.Hour)
				checkUnprovenRestart(t, config, query, clock, script)
			}
			if len(script.Started) != 0 {
				t.Fatal("unconfirmed checkpoint permitted a new run")
			}
		})
	}
}

func TestUpgradePreservesUnconfirmedRetentionPause(t *testing.T) {
	for _, tc := range []struct {
		duringJoin bool
		source     hostretention.Source
		reason     string
		action     string
	}{
		{false, hostretention.Saved, "retention_start_unconfirmed", "review_retirement_evidence"},
		{true, hostretention.Temporary, "retention_observation_unconfirmed", "stop_and_report"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			config := testConfig(t, "hold")
			query := queryFor(t, config)
			clock := clockwork.NewFakeClock()
			var pending atomic.Bool
			config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, Restart: func(string) {}}
			script := retentionfixture.NewScriptedRetention()
			config.Retention = retentionRequest(script, "30d", tc.source == hostretention.Saved)
			// Fail the first checkpoint after publication. In the second case
			// the worker cannot finish its preflight until the host requests pause.
			config.Store.SetFaultInjector(&checkpointFault{failAt: 2})
			if tc.duringJoin {
				config.Retention.Configure = func(age string, _ time.Duration) hostretention.Config {
					return hostretention.Config{OlderThan: age, Run: func(ctx context.Context, _ func(context.Context) error) hostretention.Run {
						script.Started <- ctx
						<-ctx.Done()
						return hostretention.Run{Outcome: hostretention.Interrupted}
					}}
				}
			}
			done := runLocalHost(t, config, clock)
			if tc.duringJoin {
				hostgate.Receive(t, script.Started)
			} else {
				eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Paused })
			}
			eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			s, err := query.InspectUpgrade(ctx)
			if err != nil || s.RetentionSource != tc.source || s.RetentionOlderThan != "30d" {
				t.Fatalf("upgrade snapshot %+v %v", s, err)
			}
			pending.Store(true)
			if err = query.PauseUpgrade(ctx, s); err != nil {
				t.Fatal(err)
			}
			requireRetentionPause(t, retentionObservation(t, query), tc.source, tc.reason, tc.action, len(script.Started))
			resumeParticipant(t, ctx, query, s, &pending, done)

			config.Store.SetFaultInjector(nil)
			config.Upgrade.Handoff = func() (string, string, hostretention.Source, error) {
				return loginOperation, s.Epoch, s.RetentionSource, nil
			}
			config.Retention = retentionRequest(script, s.RetentionOlderThan, false)
			clock.Advance(3 * 24 * time.Hour)
			done = runLocalHost(t, config, clock)
			eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready && st.Epoch != s.Epoch })
			after := retentionObservation(t, query)
			stopLocal(t, query, done)
			requireRetentionPause(t, after, tc.source, tc.reason, tc.action, len(script.Started))
		})
	}
}

func requireRetentionPause(t *testing.T, st hostretention.Status, source hostretention.Source, reason, action string, runs int) {
	t.Helper()
	if st.State != hostretention.Paused || st.Source != source || st.OlderThan != "30d" ||
		st.Reason != reason || st.NextAction != action || st.NextDueAt != nil || runs != 0 {
		t.Fatalf("want %s pause for %s with %s, got %+v, new runs=%d", source, reason, action, st, runs)
	}
}

// A retention-only fault must not prevent the host from journaling the
// child's exit, its replacement attempt or a later explicit stop.
type transferFault struct {
	faultfixture.BaseFaultInjector
	breakBegin bool
	stages     atomic.Int32
	proofLost  atomic.Bool
}

func (f *transferFault) OnStageBarrier(path string) error {
	// Publish, begin and finish succeed. Refuse transfer and all retries.
	if filepath.Base(path) == taskdir.SchedulerRetentionName && f.stages.Add(1) > 3 && !f.breakBegin {
		return os.ErrPermission
	}
	return nil
}

func (f *transferFault) OnDirBarrier(path string) error {
	// Break only the proof following the second rename (begin). The live
	// owner cannot overwrite these newly visible bytes with stale progress.
	if f.breakBegin && filepath.Base(path) == "scheduler-host" && f.stages.Load() == 2 && f.proofLost.CompareAndSwap(false, true) {
		return os.ErrPermission
	}
	return nil
}

func TestFailedRetentionTransferBlocksPauseAndRestoresHost(t *testing.T) {
	for _, tc := range []struct {
		name       string
		breakBegin bool
		stages     int32
		reason     string
		action     string
	}{
		{"transfer_stage", false, 4, "retention_upgrade_unverified", "stop_and_report"},
		{"begin_proof", true, 2, "retention_start_unconfirmed", "review_retirement_evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := testConfig(t, "hold")
			query := queryFor(t, config)
			clock := clockwork.NewFakeClock()
			var pending, restarted atomic.Bool
			var returning atomic.Pointer[hostclient.Snapshot]
			config.Upgrade = &Upgrade{
				Pending: func(string) (bool, error) { return pending.Load(), nil },
				Restart: func(string) { restarted.Store(true) },
				Returning: func(operation, epoch string, status hostretention.Status) error {
					s := returning.Load()
					if s == nil || operation != loginOperation || epoch != s.Epoch || status.Source != s.RetentionSource || status.OlderThan != s.RetentionOlderThan {
						return protocol.ErrIdentity
					}
					return nil
				},
			}
			script := retentionfixture.NewScriptedRetention()
			config.Retention = retentionRequest(script, "30d", true)
			fault := &transferFault{breakBegin: tc.breakBegin}
			config.Store.SetFaultInjector(fault)
			t.Cleanup(func() { config.Store.SetFaultInjector(nil) })
			done := runLocalHost(t, config, clock)
			if tc.breakBegin {
				eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.Reason == "retention_start_unconfirmed" })
			} else {
				hostgate.Receive(t, script.Started)
				script.Results <- hostretention.Run{Outcome: hostretention.Completed}
				eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Idle })
			}
			eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			s := fault.refusePause(t, ctx, query, &pending)
			pending.Store(false)
			verifyRollback(t, ctx, query, s, &returning)
			clock.Advance(3 * 24 * time.Hour)
			after := retentionObservation(t, query)
			stopLocal(t, query, done)
			requireRetentionPause(t, after, hostretention.Saved, tc.reason, tc.action, len(script.Started))
			if restarted.Load() || fault.stages.Load() != tc.stages || fault.proofLost.Load() != tc.breakBegin {
				t.Fatalf("unexpected re-entry or write: restart=%t stages=%d lost proof=%t", restarted.Load(), fault.stages.Load(), fault.proofLost.Load())
			}
		})
	}
}

func (f *transferFault) refusePause(t *testing.T, ctx context.Context, query hostclient.Query, pending *atomic.Bool) hostclient.Snapshot {
	t.Helper()
	s, err := query.InspectUpgrade(ctx)
	if err != nil || !s.Active || s.RetentionSource != hostretention.Saved {
		t.Fatalf("upgrade snapshot %+v %v", s, err)
	}
	pending.Store(true)
	err = query.PauseUpgrade(ctx, s)
	var refusal *controlfact.ControlFactError
	if !errors.As(err, &refusal) || refusal.ReasonCode != "retention_policy_write_unconfirmed" || refusal.NextAction != "stop_and_report" {
		t.Fatalf("pause must refuse unconfirmed retention transfer before activation, got %v (stages=%d, lost proof=%t)", err, f.stages.Load(), f.proofLost.Load())
	}
	return s
}

func verifyRollback(t *testing.T, ctx context.Context, query hostclient.Query, s hostclient.Snapshot, returning *atomic.Pointer[hostclient.Snapshot]) {
	t.Helper()
	query.Operation = loginOperation
	requireRollbackRefused(t, ctx, query, s) // A cleared pending flag alone is insufficient.
	returning.Store(&s)
	foreign := query
	foreign.Operation = "upgrade-v1:abcdef0123456789abcdef0123456789"
	requireRollbackRefused(t, ctx, foreign, s)
	conflict := s
	conflict.RetentionSource = hostretention.Temporary
	requireRollbackRefused(t, ctx, query, conflict)
	resumed, err := query.ResumeUpgrade(ctx, s, s.Executable)
	if err != nil || resumed != s {
		t.Fatalf("rollback lost original host: %+v %v", resumed, err)
	}
	ready, err := observeCompletedInstallation(ctx, query)
	if err != nil || !ready.Ready || ready.Epoch != s.Epoch || ready.Child == nil {
		t.Fatalf("rollback did not restore the original host: %+v %v", ready, err)
	}
}

func requireRollbackRefused(t *testing.T, ctx context.Context, query hostclient.Query, s hostclient.Snapshot) {
	t.Helper()
	if _, err := query.ResumeUpgrade(ctx, s, s.Executable); err == nil || ctx.Err() != nil {
		t.Fatalf("missing rollback refusal for %s/%s: %v", query.Operation, s.RetentionSource, err)
	}
	status, err := hostclient.Observe(ctx, query)
	if err != nil || status.Epoch != s.Epoch || status.Child != nil || status.Ready || status.State == "paused" {
		t.Fatalf("unverified rollback advanced host: %+v %v", status, err)
	}
}

func checkUnprovenRestart(t *testing.T, config Config, query hostclient.Query, clock clockwork.Clock, script *retentionfixture.ScriptedRetention) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	err := Serve(ctx, config)
	var problem *controlfact.ControlFactError
	if !errors.As(err, &problem) || problem.ReasonCode != "retention_finish_unconfirmed" {
		t.Fatalf("save implicitly authorized unresolved work: %v", err)
	}
	config.Retention = retentionRequest(script, "", false)
	done := runLocalHost(t, config, clock)
	if st := retentionObservation(t, query); st.State != hostretention.Paused || st.Reason != "retention_finish_unconfirmed" || st.LastRun != nil {
		t.Fatalf("unconfirmed last run was treated as finished: %+v", st)
	}
	stopLocal(t, query, done)
}

func TestDamagedPolicyKeepsSchedulerAvailableWithoutInventingAnAge(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	done := runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	stopLocal(t, query, done)
	file := filepath.Join(config.Store.Root, "scheduler-host", taskdir.SchedulerRetentionName)
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.Retention = retentionRequest(script, "", false)
	done = runLocalHost(t, config, clock)
	eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
	if st := retentionObservation(t, query); st.State != hostretention.Unknown || st.Source != "" || st.OlderThan != "" || st.Reason != "retention_policy_invalid" || st.NextAction != "stop_and_report" {
		t.Fatalf("damaged retention policy status: %+v", st)
	}
	stopLocal(t, query, done)
	if len(script.Started) != 0 {
		t.Fatal("damaged policy started retention")
	}
}

func TestNoRetentionUntilReplacementIsVerified(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	var pending, held atomic.Bool
	restart := make(chan string, 1)
	config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, MaintenancePending: func(string) (bool, error) { return held.Load(), nil }, Restart: func(age string) { restart <- age }}
	done := runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Idle })
	stopLocal(t, query, done)
	config.Retention = retentionRequest(script, "", false)
	done = runLocalHost(t, config, clock)
	eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	s, err := query.InspectUpgrade(ctx)
	if err != nil || s.RetentionSource != hostretention.Saved || s.RetentionOlderThan != "30d" {
		t.Fatalf("missing saved snapshot: %+v %v", s, err)
	}
	pending.Store(true)
	held.Store(true)
	conflict := s
	conflict.RetentionSource = hostretention.Temporary
	if err = query.PauseUpgrade(ctx, conflict); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("same-age override changed authenticated pause: %v", err)
	}
	if err = query.PauseUpgrade(ctx, s); err != nil {
		t.Fatal(err)
	}
	pending.Store(false)
	if _, err = query.ResumeUpgrade(ctx, conflict, config.Executable); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("same-age override changed authenticated resume: %v", err)
	}
	resume, stop := context.WithCancel(ctx)
	joined := make(chan struct{})
	var resumeErr error
	query.Operation = loginOperation
	go func() { defer close(joined); _, resumeErr = query.ResumeUpgrade(resume, s, config.Executable) }()
	t.Cleanup(func() { stop(); hostgate.Receive(t, joined) })
	if age := hostgate.Receive(t, restart); age != "30d" {
		t.Fatalf("restart passed raw input instead of selected age: %q", age)
	}
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
	clock.Advance(3 * 24 * time.Hour)
	config.Upgrade.Handoff = func() (string, string, hostretention.Source, error) {
		return loginOperation, s.Epoch, s.RetentionSource, nil
	}
	config.Retention = retentionRequest(script, s.RetentionOlderThan, false)
	done = runLocalHost(t, config, clock)
	eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready && st.Epoch != s.Epoch })
	if st := retentionObservation(t, query); st.Source != hostretention.Saved || st.State != hostretention.Idle || st.NextDueAt == nil || !st.NextDueAt.Before(clock.Now()) {
		t.Fatalf("upgrade launched maintenance: %+v", st)
	}
	hostgate.Receive(t, joined)
	if resumeErr != nil {
		t.Fatal(resumeErr)
	}
	held.Store(false)
	clock.Advance(time.Second)
	hostgate.Receive(t, script.Started)
	stopLocal(t, query, done)
}

func TestUpgradePauseRequiresJoinedRetentionAndRestoresLatestCheckpoint(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	config.Retention = hostretention.Request{OlderThan: "30d", Save: true, Configure: func(age string, _ time.Duration) hostretention.Config {
		return hostretention.Config{OlderThan: age, Run: func(ctx context.Context, beforeApply func(context.Context) error) hostretention.Run {
			if err := beforeApply(ctx); err != nil {
				return hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "checkpoint_failed"}
			}
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
			return hostretention.Run{Outcome: hostretention.Interrupted}
		}}
	}}
	var pending atomic.Bool
	config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, Restart: func(string) {}}
	done := runLocalHost(t, config, clock)
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	hostgate.Receive(t, started)
	eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	s, err := query.InspectUpgrade(ctx)
	if err != nil || s.RetentionSource != hostretention.Saved || s.RetentionOlderThan != "30d" {
		t.Fatalf("upgrade snapshot %+v %v", s, err)
	}
	epoch, present, err := journal.ReadLatest(ctx, query.Store, query.Store.RootID())
	if err != nil || !present || epoch.Epoch != s.Epoch {
		t.Fatalf("missing live epoch: %v", err)
	}
	pending.Store(true)
	sendUpgradeControl(t, ctx, epoch, "upgrade-pause")
	hostgate.Receive(t, canceled)
	waiting := eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Child == nil })
	if waiting.State != "pausing" || waiting.Ready {
		t.Fatalf("unjoined retention treated as paused: %+v", waiting)
	}
	clock.Advance(time.Hour)
	unblock()
	if err = query.PauseUpgrade(ctx, s); err != nil {
		t.Fatal(err)
	}
	pending.Store(false)
	sendUpgradeControl(t, ctx, epoch, "upgrade-resume")
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, s.RetentionOlderThan, false)
	config.Upgrade.Handoff = func() (string, string, hostretention.Source, error) {
		return loginOperation, s.Epoch, s.RetentionSource, nil
	}
	done = runLocalHost(t, config, clock)
	requireSavedDue(t, retentionObservation(t, query), clock.Now().UTC().Add(24*time.Hour), hostretention.Interrupted)
	stopLocal(t, query, done)
	if len(script.Started) != 0 {
		t.Fatal("upgrade ignored the joined interruption and started another run")
	}
}

func sendUpgradeControl(t *testing.T, ctx context.Context, epoch journal.Epoch, action string) {
	t.Helper()
	reply, err := control.Contact(ctx, epoch, action)
	if err != nil || !reply.Accepted {
		t.Fatalf("%s rejected: %+v %v", action, reply, err)
	}
}

// An explicit temporary override runs immediately. A replacement, even on
// login replay, continues that same session and its independent deadline.
func TestEqualAgeTemporaryHandoffPreservesSavedDeadlineAcrossReplay(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	done := runLocalHost(t, config, clock)
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Idle })
	due := clock.Now().UTC().Add(24 * time.Hour)
	stopLocal(t, query, done)
	var pending atomic.Bool
	config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, Restart: func(string) {}}
	config.Retention = retentionRequest(script, "30d", false)
	var temporaryDue time.Time
	for attempt := range 3 {
		clock.Advance(time.Hour)
		done = runLocalHost(t, config, clock)
		if attempt == 0 {
			hostgate.Receive(t, script.Started)
			temporaryDue = clock.Now().UTC().Add(24 * time.Hour)
		} else {
			st := retentionObservation(t, query)
			if st.Source != hostretention.Temporary || st.State != hostretention.Idle ||
				st.NextDueAt == nil || !st.NextDueAt.Equal(temporaryDue) || st.LastRun == nil || st.LastRun.Outcome != hostretention.Interrupted {
				t.Fatalf("lost temporary checkpoint on replacement %d: %+v", attempt, st)
			}
		}
		eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
		s, err := query.InspectUpgrade(t.Context())
		if err != nil || s.RetentionSource != hostretention.Temporary || s.RetentionOlderThan != "30d" {
			t.Fatalf("override lost after replacement %d: %+v %v", attempt, s, err)
		}
		if attempt == 2 {
			stopLocal(t, query, done)
			break
		}
		restartParticipant(t, query, s, &pending, done)
		if attempt == 0 {
			config.Upgrade.Handoff = func() (string, string, hostretention.Source, error) {
				return loginOperation, s.Epoch, s.RetentionSource, nil
			}
		}
	}
	config.Upgrade = nil
	config.Retention = retentionRequest(script, "", false)
	done = runLocalHost(t, config, clock)
	requireSavedDue(t, retentionObservation(t, query), due, hostretention.Completed)
	stopLocal(t, query, done)
	if len(script.Started) != 0 {
		t.Fatal("handoff replay started extra runs")
	}
}

func restartParticipant(t *testing.T, query hostclient.Query, s hostclient.Snapshot, pending *atomic.Bool, done <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	pending.Store(true)
	if err := query.PauseUpgrade(ctx, s); err != nil {
		t.Fatal(err)
	}
	resumeParticipant(t, ctx, query, s, pending, done)
}

func resumeParticipant(t *testing.T, ctx context.Context, query hostclient.Query, s hostclient.Snapshot, pending *atomic.Bool, done <-chan error) {
	t.Helper()
	epoch, present, err := journal.ReadLatest(ctx, query.Store, query.Store.RootID())
	if err != nil || !present || epoch.Epoch != s.Epoch {
		t.Fatalf("missing current host: %v", err)
	}
	pending.Store(false)
	sendUpgradeControl(t, ctx, epoch, "upgrade-resume")
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
}
