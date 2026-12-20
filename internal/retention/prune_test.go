package retention

import (
	"errors"
	"testing"
	"time"
)

func TestParseAgeAcceptsOneWholeUnit(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"30d": 30 * 24 * time.Hour,
		"12h": 12 * time.Hour,
		"90m": 90 * time.Minute,
		"1m":  time.Minute,
	} {
		got, err := ParseAge(value)
		if err != nil || got != want {
			t.Errorf("ParseAge(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
}

func TestParseAgeRejectsAmbiguousOrNonPositiveValues(t *testing.T) {
	for _, value := range []string{"", "0d", "00h", "-1d", "+1d", "1.5d", "1h30m", "90s", "30", "d", "1w", " 1d", "1d ", "999999999999d"} {
		if got, err := ParseAge(value); !errors.Is(err, ErrInvalidAge) || got != 0 {
			t.Errorf("ParseAge(%q) = %v, %v; want ErrInvalidAge", value, got, err)
		}
	}
}

func TestDecideNamesUnobservedExternalOwners(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Facts)
		want   Reason
	}{
		{"queue", func(f *Facts) { f.External.QueueRow = ObservationUnavailable }, ReasonQueueUnobserved},
		{"custody", func(f *Facts) { f.External.CustodyReleasePending = ObservationUnavailable }, ReasonCustodyUnobserved},
		{"schedule", func(f *Facts) { f.External.Schedule = ScheduleUnavailable }, ReasonScheduleUnobserved},
		{"binding fact", func(f *Facts) { f.GatewayOrigin = ObservationUnavailable }, ReasonFactsIncomplete},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := eligibleFacts()
			tc.change(&facts)
			if got := Decide(facts, testCutoff); got != Refused(tc.want) {
				t.Fatalf("Decide = %+v, want %s", got, tc.want)
			}
		})
	}
}

func TestTallyCountsEachExaminedTaskOnce(t *testing.T) {
	tally := NewTally()
	tally.RecordDecision(Eligible())
	tally.RecordDecision(Refused(ReasonTooRecent))
	tally.RecordDecision(Refused(ReasonTooRecent))
	tally.RecordDecision(Refused(ReasonQueueRowPresent))
	tally.RecordFault()
	if tally.Examined != 5 || tally.Eligible != 1 || tally.Faulted != 1 || tally.Refused() != 3 || tally.Refusals[ReasonTooRecent] != 2 {
		t.Fatalf("tally = %+v refused=%d", tally, tally.Refused())
	}
	tally.RecordSizeFault()
	if tally.Examined != 5 || tally.Eligible != 1 || tally.Faulted != 2 {
		t.Fatalf("size fault counted another task: %+v", tally)
	}
}
