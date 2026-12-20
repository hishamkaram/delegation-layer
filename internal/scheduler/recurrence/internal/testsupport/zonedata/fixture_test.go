package zonedata

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/testtime"
)

func TestPOSIXFooterFixtureClocks(t *testing.T) {
	north := []fixtureClock{
		{"2096-01-01T00:00:00Z", "2095-12-31T19:00:00-05:00", -5 * 3600},
		{"2096-07-01T00:00:00Z", "2096-06-30T20:00:00-04:00", -4 * 3600},
		{"2096-12-31T00:00:00Z", "2096-12-30T19:00:00-05:00", -5 * 3600},
		{"2096-12-31T12:00:00Z", "2096-12-31T07:00:00-05:00", -5 * 3600},
		{"2097-01-01T00:00:00Z", "2096-12-31T19:00:00-05:00", -5 * 3600},
	}
	south := []fixtureClock{
		{"2096-01-01T00:00:00Z", "2096-01-01T11:00:00+11:00", 11 * 3600},
		{"2096-07-01T00:00:00Z", "2096-07-01T10:00:00+10:00", 10 * 3600},
		{"2096-12-31T00:00:00Z", "2096-12-31T11:00:00+11:00", 11 * 3600},
		{"2096-12-31T12:00:00Z", "2096-12-31T23:00:00+11:00", 11 * 3600},
		{"2097-01-01T00:00:00Z", "2097-01-01T11:00:00+11:00", 11 * 3600},
	}
	assertFixtureClocks(t, POSIXFooter(t, false), north)
	assertFixtureClocks(t, POSIXFooter(t, true), south)
}

func TestPOSIXFooterFixtureBounds(t *testing.T) {
	legacyEnd := testtime.Parse(t, "2096-12-31T00:00:00Z")
	for _, southern := range []bool{false, true} {
		location := POSIXFooter(t, southern)
		for _, utc := range []string{"2096-12-31T00:00:00Z", "2096-12-31T12:00:00Z", "2097-01-01T00:00:00Z"} {
			probe := testtime.Parse(t, utc).In(location)
			start, end := probe.ZoneBounds()
			if start.After(probe) || end.IsZero() {
				t.Fatalf("unexpected fixture interval at %s: (%s,%s)", utc, start, end)
			}
			if !end.After(probe) {
				if probe.UTC().Year() != 2096 || !end.Equal(legacyEnd) {
					t.Fatalf("unrecognized fixture bound at %s: %s", utc, end)
				}
			}
			// A corrected Go may already return a proper forward bound. Do not
			// require the native bug to remain for the regression fixture to work.
			t.Logf("southern=%v UTC=%s end==probe:%v end<probe:%v", southern, utc, end.Equal(probe), end.Before(probe))
		}
	}
}
