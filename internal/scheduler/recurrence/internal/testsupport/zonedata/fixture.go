package zonedata

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/internal/testsupport/testtime"
)

type fixtureZone struct {
	offset int32
	dst    bool
	abbrev byte
}

type fixtureTransition struct {
	at   int64
	zone byte
}

// The TZif v2 fixture contains both required data blocks and a POSIX footer.
// All authored transitions fit the first block's signed 32-bit timestamps.
// Public LoadLocationFromTZData and independent clock fixtures check the data.
func tzdataFixture(t *testing.T, name string, zones []fixtureZone, transitions []fixtureTransition, footer string) *time.Location {
	t.Helper()
	for i, transition := range transitions {
		if transition.at < math.MinInt32 || transition.at > math.MaxInt32 || int(transition.zone) >= len(zones) {
			t.Fatal("invalid authored TZif transition")
		}
		if i > 0 && transition.at <= transitions[i-1].at {
			t.Fatal("authored TZif transitions are not strictly ordered")
		}
	}
	data := append(tzdataBlock(zones, transitions, false), tzdataBlock(zones, transitions, true)...)
	data = append(data, []byte("\n"+footer+"\n")...)
	location, err := time.LoadLocationFromTZData(name, data)
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func tzdataBlock(zones []fixtureZone, transitions []fixtureTransition, wide bool) []byte {
	data := append([]byte("TZif2"), make([]byte, 15)...)
	for _, count := range []uint32{0, 0, 0, uint32(len(transitions)), uint32(len(zones)), 8} {
		data = binary.BigEndian.AppendUint32(data, count)
	}
	for _, transition := range transitions {
		if wide {
			data = binary.BigEndian.AppendUint64(data, uint64(transition.at))
		} else {
			data = binary.BigEndian.AppendUint32(data, uint32(transition.at))
		}
	}
	for _, transition := range transitions {
		data = append(data, transition.zone)
	}
	for _, zone := range zones {
		// TZif stores the signed UTC offset in a big-endian two's-complement word.
		data = binary.BigEndian.AppendUint32(data, uint32(zone.offset))
		var dst byte
		if zone.dst {
			dst = 1
		}
		data = append(data, dst, zone.abbrev)
	}
	return append(data, []byte("STD\x00DST\x00")...)
}

func POSIXFooter(t *testing.T, southern bool) *time.Location {
	t.Helper()
	zones := []fixtureZone{{offset: -5 * 3600}, {offset: -4 * 3600, dst: true, abbrev: 4}}
	footer := "STD5DST4,M3.2.0/2,M11.1.0/2"
	var initial byte
	if southern {
		zones = []fixtureZone{{offset: 10 * 3600}, {offset: 11 * 3600, dst: true, abbrev: 4}}
		footer = "STD-10DST-11,M10.1.0/2,M4.1.0/3"
		initial = 1
	}
	transitions := []fixtureTransition{{at: testtime.Parse(t, "2000-01-01T00:00:00Z").Unix(), zone: initial}}
	return tzdataFixture(t, "fixture/POSIX", zones, transitions, footer)
}

func GapBackward(t *testing.T) *time.Location {
	t.Helper()
	zones := []fixtureZone{{}, {offset: 3600, dst: true, abbrev: 4}}
	transitions := []fixtureTransition{
		{at: testtime.Parse(t, "2000-01-01T00:00:00Z").Unix(), zone: 1},
		{at: testtime.Parse(t, "2000-01-01T00:30:00Z").Unix()},
	}
	return tzdataFixture(t, "fixture/GapThenBackward", zones, transitions, "")
}

type fixtureClock struct {
	utc, local string
	offset     int
}

func assertFixtureClocks(t *testing.T, location *time.Location, clocks []fixtureClock) {
	t.Helper()
	for _, clock := range clocks {
		utc, local := testtime.Parse(t, clock.utc), testtime.Parse(t, clock.local)
		if !local.Equal(utc) {
			t.Fatalf("authored local clock %s does not round trip to %s", clock.local, clock.utc)
		}
		actual := utc.In(location)
		_, offset := actual.Zone()
		if actual.Format(time.RFC3339) != clock.local || offset != clock.offset {
			t.Fatalf("fixture %s at %s: local=%s offset=%d; want %s offset=%d", location, clock.utc, actual.Format(time.RFC3339), offset, clock.local, clock.offset)
		}
	}
}

func PartialMinute(t *testing.T) *time.Location {
	t.Helper()
	zones := []fixtureZone{{offset: 30}, {offset: 80, dst: true, abbrev: 4}, {}}
	transitions := []fixtureTransition{
		{at: testtime.Parse(t, "2026-01-01T00:00:10Z").Unix(), zone: 1},
		{at: testtime.Parse(t, "2026-01-01T00:00:50Z").Unix(), zone: 2},
	}
	return tzdataFixture(t, "fixture/PartialMinute", zones, transitions, "")
}

func AssertGapClocks(t *testing.T, location *time.Location) {
	t.Helper()
	assertFixtureClocks(t, location, []fixtureClock{
		{"1999-12-31T23:59:00Z", "1999-12-31T23:59:00Z", 0},
		{"2000-01-01T00:00:00Z", "2000-01-01T01:00:00+01:00", 3600},
		{"2000-01-01T00:29:00Z", "2000-01-01T01:29:00+01:00", 3600},
		{"2000-01-01T00:30:00Z", "2000-01-01T00:30:00Z", 0},
		{"2000-01-01T01:00:00Z", "2000-01-01T01:00:00Z", 0},
	})
}

func Fixed(t *testing.T, offset int32) *time.Location {
	t.Helper()
	return tzdataFixture(t, "fixture/FixedSeconds", []fixtureZone{{offset: offset}}, nil, "")
}
