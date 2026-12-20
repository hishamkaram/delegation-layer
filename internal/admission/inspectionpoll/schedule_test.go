package inspectionpoll

import (
	"slices"
	"testing"
	"time"
)

func TestInspectionPollScheduleBoundsFullQueueReads(t *testing.T) {
	for _, tc := range []struct {
		name           string
		completionTick int
		wantPolls      int
	}{
		{name: "no completion", completionTick: -1, wantPolls: 20},
		{name: "completion before first observation", completionTick: 0, wantPolls: 20},
		{name: "completion between watchdogs", completionTick: 2, wantPolls: 21},
		{name: "completion at watchdog", completionTick: 5, wantPolls: 20},
		{name: "completion just before deadline", completionTick: 99, wantPolls: 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var schedule Schedule
			start := time.Unix(100, 0)
			polls := 0
			// One hundred local-proof checks fit inside the unchanged 20s
			// admission window. Persistent completion adds at most one read.
			for tick := range 100 {
				completed := tc.completionTick >= 0 && tick >= tc.completionTick
				if schedule.Due(start.Add(time.Duration(tick)*200*time.Millisecond), completed) {
					polls++
				}
			}
			if polls != tc.wantPolls {
				t.Fatalf("100 local checks caused %d full-queue reads, want %d", polls, tc.wantPolls)
			}
		})
	}
}

func TestInspectionPollScheduleCompletionPromptsOnlyOnce(t *testing.T) {
	var schedule Schedule
	start := time.Unix(100, 0)
	var observations []time.Duration
	for tick := range 13 {
		elapsed := time.Duration(tick) * 200 * time.Millisecond
		// Losing and rereading the hint cannot repeatedly bypass the watchdog.
		completed := tick >= 2 && tick != 3
		if schedule.Due(start.Add(elapsed), completed) {
			observations = append(observations, elapsed)
		}
	}
	want := []time.Duration{0, 400 * time.Millisecond, 1400 * time.Millisecond, 2400 * time.Millisecond}
	if !slices.Equal(observations, want) {
		t.Fatalf("completion prompt/watchdog observations=%v want=%v", observations, want)
	}
}

func TestInspectionPollSchedulePrefersRegisteredTerminalCallback(t *testing.T) {
	schedule := WithTerminalEvents(true, true)
	start := time.Unix(100, 0)
	var observations []time.Duration
	for tick := range 51 {
		elapsed := time.Duration(tick) * 200 * time.Millisecond
		if schedule.Due(start.Add(elapsed), tick >= 2) {
			observations = append(observations, elapsed)
		}
	}
	want := []time.Duration{0, 5 * time.Second, 10 * time.Second}
	if !slices.Equal(observations, want) {
		t.Fatalf("callback watchdog observations=%v want=%v", observations, want)
	}
}

func TestInspectionPollScheduleDoesNotCatchUpMissedWatchdogs(t *testing.T) {
	var schedule Schedule
	start := time.Unix(100, 0)
	for _, step := range []struct {
		elapsed time.Duration
		want    bool
	}{
		{elapsed: 0, want: true},
		{elapsed: 3400 * time.Millisecond, want: true},
		{elapsed: 3400 * time.Millisecond},
		{elapsed: 4399 * time.Millisecond},
		{elapsed: 4400 * time.Millisecond, want: true},
	} {
		if got := schedule.Due(start.Add(step.elapsed), false); got != step.want {
			t.Fatalf("observation due at %s=%t want=%t", step.elapsed, got, step.want)
		}
	}
}
