package recurrence

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/testtime"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/zonedata"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/lookup"
)

func TestSyntheticGapThenBackwardFixtureClocks(t *testing.T) {
	location := zonedata.GapBackward(t)
	zonedata.AssertGapClocks(t, location)
	probe := testtime.Parse(t, "2000-01-01T00:29:00Z").In(location)
	start, end := probe.ZoneBounds()
	if !start.Equal(testtime.Parse(t, "2000-01-01T00:00:00Z")) || !end.Equal(testtime.Parse(t, "2000-01-01T00:30:00Z")) {
		t.Fatalf("authored +1h interval bounds: (%s,%s)", start, end)
	}
	for _, test := range []struct {
		utc   string
		first bool
	}{{"2000-01-01T00:30:00Z", true}, {"2000-01-01T00:00:00Z", true}, {"2000-01-01T01:00:00Z", false}} {
		first, err := firstRealization(testtime.Parse(t, test.utc), location)
		if err != nil || first != test.first {
			t.Fatalf("fixture %s: first=%v err=%v; want %v", test.utc, first, err, test.first)
		}
	}
}

func TestNextSyntheticGapThenBackward(t *testing.T) {
	location := zonedata.GapBackward(t)
	after := testtime.Parse(t, "2000-01-01T00:29:00Z")
	want := testtime.Parse(t, "2000-01-01T00:30:00Z")
	for _, expression := range []string{"* * * * *", "30 0 * * *"} {
		got, err := nextInZone(expression, location, after, after.Add(24*time.Hour), lookup.Default)
		if err != nil || !got.Equal(want) {
			t.Fatalf("Next(%q): %s, %v; want first-realized local 00:30 at %s", expression, got, err, want)
		}
	}
}
