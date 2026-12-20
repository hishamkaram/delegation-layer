package recurrence

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/testtime"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/zonedata"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/lookup"
)

func assertPartialMinuteFixture(t *testing.T, location *time.Location) {
	t.Helper()
	for _, clock := range []struct {
		utc, wall string
		offset    int
	}{
		{"2026-01-01T00:00:09Z", "2026-01-01T00:00:39", 30},
		{"2026-01-01T00:00:10Z", "2026-01-01T00:01:30", 80},
		{"2026-01-01T00:00:30Z", "2026-01-01T00:01:50", 80},
		{"2026-01-01T00:00:49.999999999Z", "2026-01-01T00:02:09.999999999", 80},
		{"2026-01-01T00:00:50Z", "2026-01-01T00:00:50", 0},
		{"2026-01-01T00:00:55Z", "2026-01-01T00:00:55", 0},
		{"2026-01-01T00:01:00Z", "2026-01-01T00:01:00", 0},
	} {
		local := testtime.Parse(t, clock.utc).In(location)
		_, offset := local.Zone()
		if offset != clock.offset || local.Format("2006-01-02T15:04:05.999999999") != clock.wall {
			t.Fatalf("fixture at %s: local=%s offset=%d; want %s offset=%d", clock.utc, local, offset, clock.wall, clock.offset)
		}
	}
}

func TestNextPreservesFirstExactWallPoint(t *testing.T) {
	location := zonedata.PartialMinute(t)
	assertPartialMinuteFixture(t, location)
	after := testtime.Parse(t, "2026-01-01T00:00:55Z")
	want := testtime.Parse(t, "2026-01-01T00:01:00Z")
	through := testtime.Parse(t, "2026-01-02T00:02:00Z")
	got, err := nextInZone("1 0 * * *", location, after, through, lookup.Default)
	if err != nil || !got.Equal(want) {
		t.Fatalf("partial local minute suppressed the first exact HH:MM:00: next=%s err=%v; want %s", got, err, want)
	}
}

func TestWallPointRetainsSecondsAndNanoseconds(t *testing.T) {
	location := zonedata.PartialMinute(t)
	for _, test := range []struct{ utc, wall string }{
		{"2026-01-01T00:00:30Z", "2026-01-01T00:01:50Z"},
		{"2026-01-01T00:00:30.000000001Z", "2026-01-01T00:01:50.000000001Z"},
		{"2026-01-01T00:01:00Z", "2026-01-01T00:01:00Z"},
	} {
		if got := wallPoint(testtime.Parse(t, test.utc), location); !got.Equal(testtime.Parse(t, test.wall)) {
			t.Fatalf("exact wall point at %s = %s; want %s", test.utc, got, test.wall)
		}
	}
}
