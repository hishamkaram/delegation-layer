package streak

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func record(t *track, outcomes ...verdict.Outcome) {
	for _, o := range outcomes {
		t.record(o)
	}
}

func TestTrackConfirmsOnlyOnThreeConsecutiveHotOutcomes(t *testing.T) {
	cases := []struct {
		name     string
		outcomes []verdict.Outcome
		want     bool
	}{
		{"three hot", []verdict.Outcome{verdict.Hot(), verdict.Hot(), verdict.Hot()}, true},
		{"two hot", []verdict.Outcome{verdict.Hot(), verdict.Hot()}, false},
		{"clear resets", []verdict.Outcome{verdict.Hot(), verdict.Hot(), verdict.Clear(), verdict.Hot()}, false},
		{"unknown resets", []verdict.Outcome{verdict.Hot(), verdict.Hot(), verdict.Unknown(resourceadmission.ReasonUnreadable), verdict.Hot()}, false},
		{"streak restarts then confirms", []verdict.Outcome{verdict.Hot(), verdict.Clear(), verdict.Hot(), verdict.Hot(), verdict.Hot()}, true},
	}
	for _, tc := range cases {
		var tr track
		record(&tr, tc.outcomes...)
		if tr.confirmed() != tc.want {
			t.Errorf("%s: confirmed = %v, want %v", tc.name, tr.confirmed(), tc.want)
		}
	}
}

func TestTrackCriticalIsImmediate(t *testing.T) {
	var tr track
	tr.record(verdict.Critical())
	if !tr.confirmed() || !tr.critical {
		t.Fatalf("track = %+v, want an immediate critical confirmation", tr)
	}
}

func TestTrackSkippedOutcomeIsNotRecorded(t *testing.T) {
	var tr track
	tr.record(verdict.Skipped())
	if tr.seen {
		t.Fatal("a skipped metric must not become part of the findings")
	}
}

func TestTrackUnknownIsRememberedPastLaterClearSamples(t *testing.T) {
	var tr track
	record(&tr, verdict.Unknown(resourceadmission.ReasonCounterReset), verdict.Clear(), verdict.Clear())
	if tr.confirmed() || tr.unknown != resourceadmission.ReasonCounterReset {
		t.Fatalf("track = %+v, want unavailable counter_reset", tr)
	}
}

func TestTrackExpireKeepsConfirmedPressureAndMarksTheRest(t *testing.T) {
	var confirmed, unfinished, unseen track
	confirmed.record(verdict.Critical())
	record(&unfinished, verdict.Clear())
	confirmed.expire(resourceadmission.ReasonDeadline)
	unfinished.expire(resourceadmission.ReasonDeadline)
	unseen.expire(resourceadmission.ReasonDeadline)
	if !confirmed.confirmed() || confirmed.unknown != "" {
		t.Errorf("confirmed = %+v, want pressure kept", confirmed)
	}
	if unfinished.unknown != resourceadmission.ReasonDeadline {
		t.Errorf("unfinished = %+v, want deadline", unfinished)
	}
	if unseen.seen || unseen.unknown != "" {
		t.Errorf("unseen = %+v, want untouched", unseen)
	}
}

func TestTrackInvalidateDropsConfirmedPressure(t *testing.T) {
	var tr track
	record(&tr, verdict.Hot(), verdict.Hot(), verdict.Hot())
	tr.invalidate(resourceadmission.ReasonTargetChanged)
	if tr.confirmed() || tr.unknown != resourceadmission.ReasonTargetChanged || !tr.seen {
		t.Fatalf("track = %+v, want unavailable target_changed", tr)
	}
}

func TestTrackClearWithReasonIsRememberedAsUnavailable(t *testing.T) {
	var tr track
	tr.record(verdict.Outcome{State: verdict.StateClear, Reason: resourceadmission.ReasonPressureUnavailable})
	if tr.confirmed() || tr.unknown != resourceadmission.ReasonPressureUnavailable {
		t.Fatalf("track = %+v, want unavailable with no pressure", tr)
	}
}

func TestTrackBaselineHotIsPendingButNotCounted(t *testing.T) {
	var tr track
	tr.baseline(verdict.Hot())
	if !tr.pending() || tr.streak != 0 {
		t.Fatalf("track = %+v, want pending without a counted interval", tr)
	}
	record(&tr, verdict.Hot(), verdict.Hot())
	if tr.confirmed() {
		t.Fatal("a baseline warning plus two intervals must not confirm")
	}
	tr.record(verdict.Hot())
	if !tr.confirmed() {
		t.Fatal("three intervals after the baseline must confirm")
	}
}

func TestTrackBaselineCriticalIsImmediateAndHealthyIsNotPending(t *testing.T) {
	var critical, healthy track
	critical.baseline(verdict.Critical())
	healthy.baseline(verdict.Clear())
	if !critical.confirmed() || healthy.pending() {
		t.Fatalf("critical = %+v healthy = %+v", critical, healthy)
	}
}

func TestTrackClearedSpikeIsNoLongerPending(t *testing.T) {
	var tr track
	record(&tr, verdict.Hot(), verdict.Clear())
	if tr.pending() {
		t.Fatal("a cleared spike must not hold the check open")
	}
}
