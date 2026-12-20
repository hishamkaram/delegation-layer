package orphanbudget

import (
	"testing"
	"time"
)

func TestRuntimeRestartOrphanWorkDeadlineReservesCleanup(t *testing.T) {
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name          string
		suiteDeadline time.Time
		wantWork      time.Duration
	}{
		{name: "no suite watchdog", wantWork: 4 * time.Minute},
		{name: "ample suite time", suiteDeadline: now.Add(30 * time.Minute), wantWork: 4 * time.Minute},
		{name: "clipped work", suiteDeadline: now.Add(6 * time.Minute), wantWork: 2 * time.Minute},
		{name: "only cleanup remains", suiteDeadline: now.Add(4 * time.Minute)},
		{name: "insufficient cleanup", suiteDeadline: now.Add(3 * time.Minute)},
		{name: "expired suite", suiteDeadline: now.Add(-time.Second)},
	} {
		t.Run(test.name, func(t *testing.T) {
			deadline, err := runtimeRestartOrphanWorkDeadline(now, test.suiteDeadline)
			if test.wantWork == 0 {
				if err == nil || !deadline.IsZero() {
					t.Fatal("an exhausted work allowance authorized fixture creation")
				}
				return
			}
			if err != nil || !deadline.Equal(now.Add(test.wantWork)) {
				t.Fatalf("work deadline=%s want=%s err=%v", deadline, now.Add(test.wantWork), err)
			}
		})
	}
}
