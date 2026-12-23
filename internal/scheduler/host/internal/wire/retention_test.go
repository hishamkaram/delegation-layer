package wire

import (
	"bufio"
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func TestRetentionStatusWireRoundTripAndValidation(t *testing.T) {
	due := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)
	started := due.Add(-hostretention.Interval)
	status := hostretention.Status{State: hostretention.Idle, OlderThan: "30d", NextDueAt: &due, LastRun: &hostretention.Run{
		StartedAt: started, FinishedAt: started.Add(time.Second), Cutoff: started.Add(-30 * 24 * time.Hour),
		Outcome: hostretention.Skipped, ReasonCode: "runtime_transition_pending", NextAction: "rerun_prune",
		Counts: hostretention.Counts{Retired: 1, CleanupPending: 1}, Refusals: map[string]int{"too_recent": 3},
	}}
	decoded, err := EncodeRetention(status).Value()
	if err != nil || decoded.State != status.State || !decoded.NextDueAt.Equal(due) || !decoded.LastRun.Cutoff.Equal(status.LastRun.Cutoff) ||
		decoded.LastRun.Counts != status.LastRun.Counts || decoded.LastRun.Refusals["too_recent"] != 3 || decoded.LastRun.ReasonCode != status.LastRun.ReasonCode {
		t.Fatalf("round trip = %+v %v", decoded, err)
	}
	for name, invalid := range map[string]Retention{
		"unknown state":       {State: "sleeping", OlderThan: "30d"},
		"enabled without age": {State: hostretention.Idle},
		"disabled with age":   {State: hostretention.Disabled, OlderThan: "30d"},
		"unknown outcome":     {State: hostretention.Idle, OlderThan: "30d", LastRun: &RetentionRun{StartedAt: "2026-12-12T00:00:00Z", FinishedAt: "2026-12-12T00:00:01Z", Outcome: "partial"}},
		"bad time":            {State: hostretention.Idle, OlderThan: "30d", NextDueAt: "tomorrow"},
	} {
		if _, err := invalid.Value(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSourceAwareRetentionWire(t *testing.T) {
	due := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)
	ended := due.Add(-hostretention.Interval)
	run := &hostretention.Run{
		StartedAt: ended.Add(-time.Minute), FinishedAt: ended, Outcome: hostretention.Completed,
		Counts: hostretention.Counts{Examined: 1, Refused: 1}, Refusals: map[string]int{"too_recent": 1},
	}
	for _, want := range []hostretention.Status{
		{State: hostretention.Disabled, Source: hostretention.Off},
		{State: hostretention.Running, Source: hostretention.Temporary, OlderThan: "30d"},
		{State: hostretention.Idle, Source: hostretention.Saved, OlderThan: "30d", NextDueAt: &due, LastRun: run},
		{State: hostretention.Paused, Source: hostretention.Saved, OlderThan: "1d", Reason: "retention_policy_invalid", NextAction: "stop_and_report"},
		{State: hostretention.Paused, Source: hostretention.Temporary, OlderThan: "1d", Reason: "retention_upgrade_unverified", NextAction: "stop_and_report"},
		{State: hostretention.Unknown, Reason: "retention_policy_invalid", NextAction: "stop_and_report"},
	} {
		t.Run(want.State+"-"+string(want.Source), func(t *testing.T) {
			var data bytes.Buffer
			if err := Write(&data, RetentionV2Response{Report: EncodeObservation(want)}); err != nil {
				t.Fatal(err)
			}
			var got RetentionV2Response
			if err := Read(bufio.NewReader(&data), &got); err != nil || got.Report == nil {
				t.Fatalf("decode: %+v %v", got, err)
			}
			status, err := got.Report.Value()
			if err != nil || !reflect.DeepEqual(status, want) {
				t.Fatalf("got %+v, %v, want %+v", status, err, want)
			}
		})
	}
}

func TestRetentionObservationRejectsContradictions(t *testing.T) {
	for name, change := range map[string]func(*RetentionObservation){
		"missing source":       func(r *RetentionObservation) { r.Source = "" },
		"unknown source":       func(r *RetentionObservation) { r.Source = "future" },
		"disabled source":      func(r *RetentionObservation) { r.Source = hostretention.Off },
		"bad age":              func(r *RetentionObservation) { r.Retention.OlderThan = "0m" },
		"disabled with policy": func(r *RetentionObservation) { r.Retention.State = hostretention.Disabled },
		"unknown with policy":  func(r *RetentionObservation) { r.Retention.State = hostretention.Unknown },
		"unknown without guidance": func(r *RetentionObservation) {
			*r = RetentionObservation{Retention: Retention{State: hostretention.Unknown}}
		},
		"paused without guidance": func(r *RetentionObservation) { r.Retention.State = hostretention.Paused },
		"running with due time":   func(r *RetentionObservation) { r.Retention.State = hostretention.Running },
		"bad timestamp":           func(r *RetentionObservation) { r.Retention.NextDueAt = "tomorrow" },
		"wrong interval":          func(r *RetentionObservation) { r.Retention.NextDueAt = "2026-12-11T01:00:00Z" },
		"invalid run time":        func(r *RetentionObservation) { r.Retention.LastRun.FinishedAt = "2026-01-01T00:00:00Z" },
		"unexpected outcome":      func(r *RetentionObservation) { r.Retention.LastRun.Outcome = "unknown" },
		"fault without pause":     func(r *RetentionObservation) { r.Retention.LastRun.Outcome = hostretention.Fault },
		"negative count":          func(r *RetentionObservation) { r.Retention.LastRun.Counts.Retired = -1 },
		"refusal mismatch":        func(r *RetentionObservation) { r.Retention.LastRun.Refusals = map[string]int{"too_recent": 1} },
		"unsafe action":           func(r *RetentionObservation) { r.Retention.LastRun.NextAction = "action\nvalue" },
	} {
		t.Run(name, func(t *testing.T) {
			report := RetentionObservation{Source: hostretention.Saved, Retention: Retention{
				State: hostretention.Idle, OlderThan: "30d", NextDueAt: "2026-12-12T00:00:00Z",
				LastRun: &RetentionRun{StartedAt: "2026-12-10T23:59:59Z", FinishedAt: "2026-12-11T00:00:00Z", Outcome: hostretention.Completed},
			}}
			change(&report)
			if got, err := report.Value(); !errors.Is(err, hostretention.ErrInvalid) || got != (hostretention.Status{}) {
				t.Fatalf("invalid report yielded %+v, %v", got, err)
			}
		})
	}
}
