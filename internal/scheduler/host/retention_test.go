package host

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"
)

// scriptedRetention records each run's context and returns the next result
// once the test releases it.
type scriptedRetention struct {
	started chan context.Context
	results chan RetentionRun
}

func newScriptedRetention() *scriptedRetention {
	return &scriptedRetention{started: make(chan context.Context, 4), results: make(chan RetentionRun, 4)}
}

func (r *scriptedRetention) config() RetentionConfig {
	return RetentionConfig{OlderThan: "30d", Run: func(ctx context.Context) RetentionRun {
		r.started <- ctx
		select {
		case result := <-r.results:
			return result
		case <-ctx.Done():
			return RetentionRun{Outcome: RetentionInterrupted, NextAction: "rerun_prune"}
		}
	}}
}

func requireNoRun(t *testing.T, r *scriptedRetention) {
	t.Helper()
	select {
	case <-r.started:
		t.Fatal("retention ran when it was not due")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRetentionLoopIsOffWithoutConfiguration(t *testing.T) {
	loop := retentionLoop{clock: clockwork.NewFakeClock()}
	loop.start(t.Context())
	if loop.done != nil || loop.status() != (RetentionStatus{State: RetentionDisabled}) {
		t.Fatalf("unconfigured retention = %+v", loop.status())
	}
}

func TestRetentionLoopRunsAgainOnlyAfterTheIntervalSinceCompletion(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := newScriptedRetention()
	loop := retentionLoop{config: script.config(), clock: clock}
	loop.start(t.Context())
	receive(t, script.started)
	loop.start(t.Context()) // An in-flight run is never overlapped.
	requireNoRun(t, script)
	if loop.status().State != RetentionRunning {
		t.Fatalf("in-flight status = %+v", loop.status())
	}
	clock.Advance(time.Hour) // The run's duration does not count toward the interval.
	script.results <- RetentionRun{Outcome: RetentionCompleted, Counts: RetentionCounts{Retired: 2}}
	loop.finish(receive(t, loop.done))
	finished := clock.Now().UTC()
	status := loop.status()
	if status.State != RetentionIdle || status.NextDueAt == nil || !status.NextDueAt.Equal(finished.Add(RetentionInterval)) || status.LastRun == nil || status.LastRun.Counts.Retired != 2 {
		t.Fatalf("finished status = %+v", status)
	}
	if !status.LastRun.FinishedAt.Equal(finished) || status.LastRun.StartedAt.After(status.LastRun.FinishedAt) {
		t.Fatalf("run stamps = %+v", status.LastRun)
	}
	// Hourly rechecks before the due time do not start a run.
	for range int(RetentionInterval/retentionRecheck) - 1 {
		clock.Advance(retentionRecheck)
		receive(t, loop.timer.Chan())
		loop.tick(t.Context())
		requireNoRun(t, script)
	}
	clock.Advance(retentionRecheck)
	receive(t, loop.timer.Chan())
	loop.tick(t.Context())
	receive(t, script.started)
}

func TestRetentionLoopCoalescesAWakeLongAfterTheDueTime(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := newScriptedRetention()
	loop := retentionLoop{config: script.config(), clock: clock}
	loop.start(t.Context())
	receive(t, script.started)
	script.results <- RetentionRun{Outcome: RetentionCompleted}
	loop.finish(receive(t, loop.done))
	// A machine asleep for three intervals wakes to one pending timer.
	clock.Advance(3 * RetentionInterval)
	receive(t, loop.timer.Chan())
	loop.tick(t.Context())
	receive(t, script.started)
	requireNoRun(t, script)
}

func TestRetentionLoopPausesOnAFaultAndRetriesOtherOutcomes(t *testing.T) {
	for _, outcome := range []string{RetentionSkipped, RetentionInterrupted, RetentionCompleted} {
		clock := clockwork.NewFakeClock()
		script := newScriptedRetention()
		loop := retentionLoop{config: script.config(), clock: clock}
		loop.start(t.Context())
		receive(t, script.started)
		script.results <- RetentionRun{Outcome: outcome, ReasonCode: "runtime_transition_pending"}
		loop.finish(receive(t, loop.done))
		if status := loop.status(); status.State != RetentionIdle || status.NextDueAt == nil {
			t.Fatalf("%s did not schedule a retry: %+v", outcome, status)
		}
	}
	clock := clockwork.NewFakeClock()
	script := newScriptedRetention()
	loop := retentionLoop{config: script.config(), clock: clock}
	loop.start(t.Context())
	receive(t, script.started)
	script.results <- RetentionRun{Outcome: RetentionFault, ReasonCode: "evidence_fault", NextAction: "stop_and_report"}
	loop.finish(receive(t, loop.done))
	status := loop.status()
	if status.State != RetentionPaused || status.NextDueAt != nil || loop.timer != nil || status.LastRun.ReasonCode != "evidence_fault" {
		t.Fatalf("fault did not latch: %+v", status)
	}
	loop.start(t.Context())
	requireNoRun(t, script)
}

func TestRetentionLoopStopCancelsTheRunAndSchedulesNoMore(t *testing.T) {
	clock := clockwork.NewFakeClock()
	script := newScriptedRetention()
	loop := retentionLoop{config: script.config(), clock: clock}
	loop.start(t.Context())
	runCtx := receive(t, script.started)
	loop.stopScheduling()
	<-runCtx.Done()
	loop.finish(receive(t, loop.done))
	if loop.timer != nil || loop.status().LastRun.Outcome != RetentionInterrupted {
		t.Fatalf("stopped loop = %+v timer=%v", loop.status(), loop.timer)
	}
	loop.start(t.Context())
	requireNoRun(t, script)
}

func TestRetentionLoopStopWithdrawsTheNextDueTime(t *testing.T) {
	script := newScriptedRetention()
	loop := retentionLoop{config: script.config(), clock: clockwork.NewFakeClock()}
	loop.start(t.Context())
	receive(t, script.started)
	script.results <- RetentionRun{Outcome: RetentionCompleted}
	loop.finish(receive(t, loop.done))
	if loop.status().NextDueAt == nil {
		t.Fatal("idle loop reported no next due time")
	}
	loop.stopScheduling()
	if status := loop.status(); status.NextDueAt != nil || loop.timer != nil {
		t.Fatalf("stopping loop still promises a run: %+v", status)
	}
}

func TestRetentionStatusWireRoundTripAndValidation(t *testing.T) {
	due := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)
	started := due.Add(-RetentionInterval)
	status := RetentionStatus{State: RetentionIdle, OlderThan: "30d", NextDueAt: &due, LastRun: &RetentionRun{
		StartedAt: started, FinishedAt: started.Add(time.Second), Cutoff: started.Add(-30 * 24 * time.Hour),
		Outcome: RetentionSkipped, ReasonCode: "runtime_transition_pending", NextAction: "rerun_prune",
		Counts: RetentionCounts{Retired: 1, CleanupPending: 1}, Refusals: map[string]int{"too_recent": 3},
	}}
	decoded, err := retentionWire(status).value()
	if err != nil || decoded.State != status.State || !decoded.NextDueAt.Equal(due) || !decoded.LastRun.Cutoff.Equal(status.LastRun.Cutoff) ||
		decoded.LastRun.Counts != status.LastRun.Counts || decoded.LastRun.Refusals["too_recent"] != 3 || decoded.LastRun.ReasonCode != status.LastRun.ReasonCode {
		t.Fatalf("round trip = %+v %v", decoded, err)
	}
	for name, invalid := range map[string]wireRetention{
		"unknown state":       {State: "sleeping", OlderThan: "30d"},
		"enabled without age": {State: RetentionIdle},
		"disabled with age":   {State: RetentionDisabled, OlderThan: "30d"},
		"unknown outcome":     {State: RetentionIdle, OlderThan: "30d", LastRun: &wireRetentionRun{StartedAt: "2026-12-12T00:00:00Z", FinishedAt: "2026-12-12T00:00:01Z", Outcome: "partial"}},
		"bad time":            {State: RetentionIdle, OlderThan: "30d", NextDueAt: "tomorrow"},
	} {
		if _, err := invalid.value(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestHostServesRetentionAndJoinsItOnStop drives the real host loop: the
// first run starts at once, status reports it, and stop cancels and joins
// the in-flight run before serve returns.
func TestHostServesRetentionAndJoinsItOnStop(t *testing.T) {
	config := testConfig(t, "retention")
	script := newScriptedRetention()
	config.Retention = script.config()
	clock := clockwork.NewFakeClock()
	done := runLocalHost(t, config, clock)
	query := queryFor(t, config)
	receive(t, script.started)
	running, err := ObserveRetention(t.Context(), query)
	if err != nil || running.State != RetentionRunning || running.OlderThan != "30d" {
		t.Fatalf("running report = %+v %v", running, err)
	}
	script.results <- RetentionRun{Outcome: RetentionCompleted, Counts: RetentionCounts{Retired: 1}}
	idle := eventuallyRetention(t, query, func(status RetentionStatus) bool { return status.State == RetentionIdle })
	if idle.LastRun == nil || idle.LastRun.Counts.Retired != 1 || idle.NextDueAt == nil {
		t.Fatalf("idle report = %+v", idle)
	}
	clock.Advance(RetentionInterval)
	second := receive(t, script.started)
	stopLocal(t, query, done)
	select {
	case <-second.Done():
	default:
		t.Fatal("serve returned before cancelling the in-flight retention run")
	}
}

func TestHostReportsRetentionDisabledByDefault(t *testing.T) {
	config := testConfig(t, "retention")
	done := runLocalHost(t, config, clockwork.NewFakeClock())
	query := queryFor(t, config)
	status := eventuallyRetention(t, query, func(RetentionStatus) bool { return true })
	if status != (RetentionStatus{State: RetentionDisabled}) {
		t.Fatalf("default retention = %+v", status)
	}
	stopLocal(t, query, done)
}

func eventuallyRetention(t *testing.T, query Query, predicate func(RetentionStatus) bool) RetentionStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var last RetentionStatus
	var lastErr error
	for ctx.Err() == nil {
		last, lastErr = ObserveRetention(ctx, query)
		if lastErr == nil && predicate(last) {
			return last
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	t.Fatalf("retention report did not arrive: %+v err=%v", last, lastErr)
	return RetentionStatus{}
}

// TestObserveRetentionFromAHostWithoutTheQuery uses the historical control
// fixture, which answers every action with a plain status frame.
func TestObserveRetentionFromAHostWithoutTheQuery(t *testing.T) {
	for _, tc := range []struct {
		code  string
		state string
		err   error
	}{
		{code: "invalid_control", state: RetentionUnsupported},
		{code: "", err: ErrRetentionInvalid},
		{code: "identity", err: ErrIdentity},
	} {
		t.Run("code="+tc.code, func(t *testing.T) {
			status, err := observeHistoricalRetention(t, tc.code)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || status.State != "" {
					t.Fatalf("report = %+v err = %v, want %v", status, err, tc.err)
				}
				return
			}
			if err != nil || status != (RetentionStatus{State: tc.state}) {
				t.Fatalf("report = %+v err = %v", status, err)
			}
		})
	}
}

func observeHistoricalRetention(t *testing.T, code string) (RetentionStatus, error) {
	t.Helper()
	config := testConfig(t, "hold")
	endpoint, err := newEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	epoch := epochFixture(t, config, endpoint)
	if _, err = publishRecord(t.Context(), journalForStore(t, config.Store), epochName(1), epoch); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	t.Cleanup(func() {
		if closeErr := endpoint.close(); closeErr != nil {
			t.Error(closeErr)
		}
		if serveErr := receive(t, done); serveErr != nil {
			t.Error(serveErr)
		}
	})
	go func() { done <- serveHistoricalStatus(endpoint, epoch, "ready", code) }()
	return ObserveRetention(t.Context(), queryFor(t, config))
}
