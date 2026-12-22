package cadence

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"

	"github.com/jonboulle/clockwork"
)

func TestRetentionLoopWorkerCancellationNeverEntersPrune(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	config := hostretention.Config{OlderThan: "30d", Run: func(context.Context, func(context.Context) error) hostretention.Run {
		t.Fatal("canceled worker entered prune")
		return hostretention.Run{}
	}}
	result := runCycle(ctx, clockwork.NewFakeClock(), config, nil)
	if result.failure != "" || result.run == nil || result.run.Outcome != hostretention.Interrupted {
		t.Fatalf("lost interruption: %+v", result)
	}
}

func TestRetentionLoopRefusesSuccessWithoutAStart(t *testing.T) {
	config := hostretention.Config{OlderThan: "30d", Run: func(context.Context, func(context.Context) error) hostretention.Run {
		return hostretention.Run{Outcome: hostretention.Completed}
	}}
	result := runCycle(t.Context(), clockwork.NewFakeClock(), config, nil)
	if result.failure != "retention_observation_unconfirmed" || result.run != nil {
		t.Fatalf("accepted completion without activation: %+v", result)
	}
}

func requireNoRun(t *testing.T, r *retentionfixture.ScriptedRetention) {
	t.Helper()
	select {
	case <-r.Started:
		t.Fatal("retention ran when it was not due")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRetentionLoopIsOffWithoutConfiguration(t *testing.T) {
	loop := Loop{clock: clockwork.NewFakeClock()}
	loop.Start(t.Context())
	if loop.done != nil || loop.Status() != (hostretention.Status{State: hostretention.Disabled}) {
		t.Fatalf("unconfigured retention = %+v", loop.Status())
	}
}

func TestRetentionLoopRunsAgainOnlyAfterTheIntervalSinceCompletion(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	loop := Loop{config: script.Config(), clock: clock}
	loop.Start(t.Context())
	hostgate.Receive(t, script.Started)
	loop.Start(t.Context()) // An in-flight run is never overlapped.
	requireNoRun(t, script)
	if loop.Status().State != hostretention.Running {
		t.Fatalf("in-flight status = %+v", loop.Status())
	}
	clock.Advance(time.Hour) // The run's duration does not count toward the interval.
	script.Results <- hostretention.Run{Outcome: hostretention.Completed, Counts: hostretention.Counts{Examined: 2, Eligible: 2, Retired: 2}}
	loop.Finish(hostgate.Receive(t, loop.done))
	finished := clock.Now().UTC()
	status := loop.Status()
	if status.State != hostretention.Idle || status.NextDueAt == nil || !status.NextDueAt.Equal(finished.Add(hostretention.Interval)) || status.LastRun == nil || status.LastRun.Counts.Retired != 2 {
		t.Fatalf("finished status = %+v", status)
	}
	if !status.LastRun.FinishedAt.Equal(finished) || status.LastRun.StartedAt.After(status.LastRun.FinishedAt) {
		t.Fatalf("run stamps = %+v", status.LastRun)
	}
	// Hourly rechecks before the due time do not start a run.
	for range int(hostretention.Interval/retentionRecheck) - 1 {
		clock.Advance(retentionRecheck)
		hostgate.Receive(t, loop.timer.Chan())
		loop.Tick(t.Context())
		requireNoRun(t, script)
	}
	clock.Advance(retentionRecheck)
	hostgate.Receive(t, loop.timer.Chan())
	loop.Tick(t.Context())
	hostgate.Receive(t, script.Started)
}

func TestRetentionLoopCoalescesAWakeLongAfterTheDueTime(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	loop := Loop{config: script.Config(), clock: clock}
	loop.Start(t.Context())
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	loop.Finish(hostgate.Receive(t, loop.done))
	// A machine asleep for three intervals wakes to one pending timer.
	clock.Advance(3 * hostretention.Interval)
	hostgate.Receive(t, loop.timer.Chan())
	loop.Tick(t.Context())
	hostgate.Receive(t, script.Started)
	requireNoRun(t, script)
}

func TestRetentionLoopPausesOnAFaultAndRetriesOtherOutcomes(t *testing.T) {
	for _, outcome := range []string{hostretention.Skipped, hostretention.Interrupted, hostretention.Completed} {
		clock := clockwork.NewFakeClock()
		script := retentionfixture.NewScriptedRetention()
		loop := Loop{config: script.Config(), clock: clock}
		loop.Start(t.Context())
		hostgate.Receive(t, script.Started)
		script.Results <- hostretention.Run{Outcome: outcome, ReasonCode: "runtime_transition_pending"}
		loop.Finish(hostgate.Receive(t, loop.done))
		if status := loop.Status(); status.State != hostretention.Idle || status.NextDueAt == nil {
			t.Fatalf("%s did not schedule a retry: %+v", outcome, status)
		}
	}
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	loop := Loop{config: script.Config(), clock: clock}
	loop.Start(t.Context())
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "evidence_fault", NextAction: "stop_and_report"}
	loop.Finish(hostgate.Receive(t, loop.done))
	status := loop.Status()
	if status.State != hostretention.Paused || status.NextDueAt != nil || loop.timer != nil || status.LastRun.ReasonCode != "evidence_fault" {
		t.Fatalf("fault did not latch: %+v", status)
	}
	loop.Start(t.Context())
	requireNoRun(t, script)
}

func TestRetentionLoopStopCancelsTheRunAndSchedulesNoMore(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := retentionfixture.NewScriptedRetention()
	loop := Loop{config: script.Config(), clock: clock}
	loop.Start(t.Context())
	runCtx := hostgate.Receive(t, script.Started)
	loop.StopScheduling()
	<-runCtx.Done()
	loop.Finish(hostgate.Receive(t, loop.done))
	if loop.timer != nil || loop.Status().LastRun.Outcome != hostretention.Interrupted {
		t.Fatalf("stopped loop = %+v timer=%v", loop.Status(), loop.timer)
	}
	loop.Start(t.Context())
	requireNoRun(t, script)
}

func TestRetentionLoopStopWithdrawsTheNextDueTime(t *testing.T) {
	script := retentionfixture.NewScriptedRetention()
	loop := Loop{config: script.Config(), clock: clockwork.NewFakeClock()}
	loop.Start(t.Context())
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	loop.Finish(hostgate.Receive(t, loop.done))
	if loop.Status().NextDueAt == nil {
		t.Fatal("idle loop reported no next due time")
	}
	loop.StopScheduling()
	if status := loop.Status(); status.NextDueAt != nil || loop.timer != nil {
		t.Fatalf("stopping loop still promises a run: %+v", status)
	}
}
