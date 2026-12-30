package host

import (
	"bufio"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	hostcontrol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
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
	config.Retention = hostretention.Request{
		OlderThan: "30d",
		Configure: func(string, time.Duration) hostretention.Config { return script.Config() },
	}
	clock := clockwork.NewFakeClock()
	done := runLocalHost(t, config, clock)
	query := queryFor(t, config)
	hostgate.Receive(t, script.Started)
	running, err := hostclient.ObserveRetention(t.Context(), query)
	if err != nil || running.State != hostretention.Running || running.Source != hostretention.Temporary || running.OlderThan != "30d" {
		t.Fatalf("running report = %+v %v", running, err)
	}
	checkLegacyRetentionReader(t, query)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed, Counts: hostretention.Counts{Examined: 1, Eligible: 1, Retired: 1}}
	idle := eventuallyRetention(t, query, func(status hostretention.Status) bool { return status.State == hostretention.Idle })
	if idle.Source != hostretention.Temporary || idle.LastRun == nil || idle.LastRun.Counts.Retired != 1 || idle.NextDueAt == nil {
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

func checkLegacyRetentionReader(t *testing.T, query hostclient.Query) {
	t.Helper()
	epoch, present, err := hostjournal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("live epoch: %t %v", present, err)
	}
	// Old clients still use the original strict decoder and action.
	legacy, err := hostcontrol.Exchange[hostwire.RetentionResponse](t.Context(), epoch, "retention")
	if err != nil || legacy.Code != "" || legacy.Retention == nil || legacy.Retention.State != hostretention.Running ||
		legacy.Retention.OlderThan != "30d" || legacy.Status.Epoch != epoch.Epoch {
		t.Fatalf("legacy report = %+v %v", legacy, err)
	}
}

func TestHostReportsRetentionDisabledByDefault(t *testing.T) {
	config := testConfig(t, "retention")
	done := runLocalHost(t, config, clockwork.NewFakeClock())
	query := queryFor(t, config)
	status := eventuallyRetention(t, query, func(hostretention.Status) bool { return true })
	if status != (hostretention.Status{State: hostretention.Disabled, Source: hostretention.Off}) {
		t.Fatalf("default retention = %+v", status)
	}
	observed, err := hostclient.Observe(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := hostclient.ObserveRetentionAt(t.Context(), query, observed); err != nil || same != status {
		t.Fatalf("same host: %+v %v", same, err)
	}
	observed.Epoch = "different"
	if _, err := hostclient.ObserveRetentionAt(t.Context(), query, observed); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("different generation: %v", err)
	}
	stopLocal(t, query, done)
}

func eventuallyRetention(t *testing.T, query hostclient.Query, predicate func(hostretention.Status) bool) hostretention.Status {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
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
			status, err := observeHistoricalRetention(t, tc.code, nil)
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

func TestRetentionLegacyHostReportsAgeWithoutInventingSource(t *testing.T) {
	status, err := observeHistoricalRetention(t, "invalid_control", &hostwire.Retention{State: "idle", OlderThan: "30d"})
	if err != nil || status != (hostretention.Status{State: hostretention.Idle, OlderThan: "30d"}) {
		t.Fatalf("legacy status = %+v %v", status, err)
	}
}

func TestUnreadablePolicyHasNoLegacyAge(t *testing.T) {
	response := controlResponse{retention: &hostretention.Status{State: hostretention.Unknown, Reason: "retention_policy_invalid", NextAction: "stop_and_report"}}
	if reply := response.legacyRetention(); reply.Retention != nil || reply.Code != "retention_unavailable" {
		t.Fatalf("unreadable policy reported as configured: %+v", reply)
	}
}

func observeHistoricalRetention(t *testing.T, code string, legacy *hostwire.Retention) (hostretention.Status, error) {
	t.Helper()
	config := testConfig(t, "hold")
	endpoint, err := newEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := endpoint.close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	epoch := epochFixture(t, config, endpoint)
	if _, err = hostjournal.Publish(t.Context(), journalForStore(t, config.Store), hostjournal.EpochName(1), epoch); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	t.Cleanup(func() {
		if serveErr := hostgate.Receive(t, done); serveErr != nil {
			t.Error(serveErr)
		}
	})
	go func() {
		err := serveHistoricalStatus(endpoint, epoch, "ready", code)
		if err == nil && code == "invalid_control" {
			err = serveLegacyRetention(endpoint, epoch, legacy)
		}
		done <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	return hostclient.ObserveRetention(ctx, queryFor(t, config))
}

func serveLegacyRetention(e *endpoint, epoch hostjournal.Epoch, legacy *hostwire.Retention) (resultErr error) {
	conn, err := e.listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, conn.Close()) }()
	if err = conn.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		return err
	}
	var request hostwire.Request
	if err = hostwire.Read(bufio.NewReader(conn), &request); err != nil {
		return err
	}
	if err = hostcontrol.AuthenticateRequest(conn, epoch, request); err != nil || request.Action != "retention" {
		return errors.Join(protocol.ErrIdentity, err)
	}
	reply := hostwire.RetentionResponse{
		Status:    hostwire.Status{State: "ready", Epoch: epoch.Epoch, Host: epoch.Host, Protocol: epoch.Protocol, BuildID: epoch.BuildID},
		Retention: legacy,
	}
	if legacy == nil {
		reply.Code = "invalid_control"
	}
	return hostwire.Write(conn, reply)
}
