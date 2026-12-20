package host

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"

	"github.com/jonboulle/clockwork"
)

// TestHostServesRetentionAndJoinsItOnStop drives the real host loop: the
// first run starts at once, status reports it, and stop cancels and joins
// the in-flight run before serve returns.
func TestHostServesRetentionAndJoinsItOnStop(t *testing.T) {
	config := testConfig(t, "retention")
	script := retentionfixture.NewScriptedRetention()
	config.Retention = script.Config()
	clock := clockwork.NewFakeClock()
	done := runLocalHost(t, config, clock)
	query := queryFor(t, config)
	hostgate.Receive(t, script.Started)
	running, err := hostclient.ObserveRetention(t.Context(), query)
	if err != nil || running.State != hostretention.Running || running.OlderThan != "30d" {
		t.Fatalf("running report = %+v %v", running, err)
	}
	script.Results <- hostretention.Run{Outcome: hostretention.Completed, Counts: hostretention.Counts{Retired: 1}}
	idle := eventuallyRetention(t, query, func(status hostretention.Status) bool { return status.State == hostretention.Idle })
	if idle.LastRun == nil || idle.LastRun.Counts.Retired != 1 || idle.NextDueAt == nil {
		t.Fatalf("idle report = %+v", idle)
	}
	clock.Advance(hostretention.Interval)
	second := hostgate.Receive(t, script.Started)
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
	status := eventuallyRetention(t, query, func(hostretention.Status) bool { return true })
	if status != (hostretention.Status{State: hostretention.Disabled}) {
		t.Fatalf("default retention = %+v", status)
	}
	stopLocal(t, query, done)
}

func eventuallyRetention(t *testing.T, query hostclient.Query, predicate func(hostretention.Status) bool) hostretention.Status {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var last hostretention.Status
	var lastErr error
	for ctx.Err() == nil {
		last, lastErr = hostclient.ObserveRetention(ctx, query)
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
	return hostretention.Status{}
}

// TestObserveRetentionFromAHostWithoutTheQuery uses the historical control
// fixture, which answers every action with a plain status frame.
func TestObserveRetentionFromAHostWithoutTheQuery(t *testing.T) {
	for _, tc := range []struct {
		code  string
		state string
		err   error
	}{
		{code: "invalid_control", state: hostretention.Unsupported},
		{code: "", err: hostretention.ErrInvalid},
		{code: "identity", err: protocol.ErrIdentity},
	} {
		t.Run("code="+tc.code, func(t *testing.T) {
			status, err := observeHistoricalRetention(t, tc.code)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || status.State != "" {
					t.Fatalf("report = %+v err = %v, want %v", status, err, tc.err)
				}
				return
			}
			if err != nil || status != (hostretention.Status{State: tc.state}) {
				t.Fatalf("report = %+v err = %v", status, err)
			}
		})
	}
}

func observeHistoricalRetention(t *testing.T, code string) (hostretention.Status, error) {
	t.Helper()
	config := testConfig(t, "hold")
	endpoint, err := newEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	epoch := epochFixture(t, config, endpoint)
	if _, err = hostjournal.Publish(t.Context(), journalForStore(t, config.Store), hostjournal.EpochName(1), epoch); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	t.Cleanup(func() {
		if closeErr := endpoint.close(); closeErr != nil {
			t.Error(closeErr)
		}
		if serveErr := hostgate.Receive(t, done); serveErr != nil {
			t.Error(serveErr)
		}
	})
	go func() { done <- serveHistoricalStatus(endpoint, epoch, "ready", code) }()
	return hostclient.ObserveRetention(t.Context(), queryFor(t, config))
}
