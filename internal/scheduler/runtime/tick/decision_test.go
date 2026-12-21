package tick

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/grammar"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testclock"
)

func TestSchedulerDecisionUsesExistingRecurrenceSemantics(t *testing.T) {
	for _, test := range []struct{ cron, zone, after, due string }{
		{"0 0 15 * MON", "UTC", "2026-06-01T00:00:00Z", "2026-06-08T00:00:00Z"},
		{"5/20 * * * *", "UTC", "2026-01-01T00:06:00Z", "2026-01-01T00:25:00Z"},
		{"30 2 * * *", "Europe/Berlin", "2026-03-28T01:30:00Z", "2026-03-30T00:30:00Z"},
		{"30 2 * * *", "Europe/Berlin", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"},
	} {
		t.Run(test.after+test.zone, func(t *testing.T) {
			summary := contract.ScheduleSummary{
				Header: contract.DefinitionHeader{Cron: test.cron, Timezone: test.zone},
				State:  contract.StateEnabled, Cursor: testclock.Instant(test.after),
			}
			input := Input{Summary: summary, Startup: summary.Cursor, Now: testclock.Instant(test.due), AdmissionAvailable: true}
			decision, err := Decide(input)
			if err != nil || !decision.Due.Equal(testclock.Instant(test.due)) || decision.Skip != nil {
				t.Fatalf("decision=%+v error=%v", decision, err)
			}
		})
	}
}

func TestSchedulerDecisionWindowStartupAndReleasedCapacity(t *testing.T) {
	created := testclock.Instant("2026-01-01T00:00:00Z")
	due := created.Add(time.Minute)
	base := Input{Summary: contract.ScheduleSummary{
		Header: contract.DefinitionHeader{Cron: "* * * * *", Timezone: "UTC"},
		State:  contract.StateEnabled, Cursor: created,
	}, Startup: created.Add(30 * time.Second), AdmissionAvailable: true}
	for _, offset := range []time.Duration{0, ClaimWindow - time.Nanosecond, ClaimWindow} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			input := base
			input.Now = due.Add(offset)
			decision, err := Decide(input)
			if err != nil {
				t.Fatal(err)
			}
			if offset < ClaimWindow {
				if !decision.Due.Equal(due) || decision.Skip != nil {
					t.Fatalf("eligible boundary: %+v", decision)
				}
			} else if decision.Skip == nil || decision.Skip.Reason != contract.SkipMissedUnavailable {
				t.Fatalf("expiry boundary: %+v", decision)
			}
		})
	}
	base.Now, base.Held, base.AdmissionAvailable = due.Add(ClaimWindow), due, false
	decision, err := Decide(base)
	if err != nil || decision.Skip == nil || decision.Skip.Reason != contract.SkipMissedCapacity {
		t.Fatalf("released at expiry with full capacity: %+v %v", decision, err)
	}
	base.Startup, base.Now = due, due
	decision, err = Decide(base)
	if err != nil || decision.Skip == nil || decision.Skip.Reason != contract.SkipMissedUnavailable {
		t.Fatalf("startup watermark must win: %+v %v", decision, err)
	}
}

func TestSchedulerDecisionRangeExhaustionAndFaultsRemainExplicit(t *testing.T) {
	input := Input{Summary: contract.ScheduleSummary{
		Header: contract.DefinitionHeader{Cron: "* * * * *", Timezone: "UTC"},
		Cursor: testclock.Instant("2262-04-11T23:47:00Z"), State: contract.StateEnabled,
	}}
	if _, err := Decide(input); !errors.Is(err, recurrence.ErrRangeExhausted) {
		t.Fatalf("range exhaustion=%v", err)
	}
	input.Summary.Header.Cron = "invalid"
	if _, err := Decide(input); !errors.Is(err, grammar.ErrInvalidExpression) {
		t.Fatalf("invalid recurrence=%v", err)
	}
}
