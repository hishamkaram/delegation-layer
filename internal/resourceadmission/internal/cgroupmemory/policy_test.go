package cgroupmemory_test

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroupmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestPSIOutcomeNeedsAPositiveElapsedShare(t *testing.T) {
	prev, cur := measurement.Observed(uint64(1_000)), measurement.Observed(uint64(1_000+samplefixture.OnePercentStall))
	if got := cgroupmemory.PSI(prev, cur, time.Second).State; got != verdict.StateHot {
		t.Fatalf("state = %d, want hot at exactly 1%%", got)
	}
	if got := cgroupmemory.PSI(prev, cur, 2*time.Second).State; got != verdict.StateClear {
		t.Fatalf("state = %d, want clear when the same stall spans a longer interval", got)
	}
	if got := cgroupmemory.PSI(cur, prev, time.Second); got.Reason != resourceadmission.ReasonCounterReset {
		t.Fatalf("outcome = %+v, want counter_reset", got)
	}
}

func TestHeadroomLowUsesTheLimitReserve(t *testing.T) {
	cases := []struct {
		name         string
		limit, usage uint64
		want         bool
	}{
		{"big limit, headroom at 1 GiB", 16 * samplefixture.GiB, 15 * samplefixture.GiB, false},
		{"big limit, headroom just under 1 GiB", 16 * samplefixture.GiB, 15*samplefixture.GiB + 1, true},
		{"small limit uses ten percent", 2 * samplefixture.GiB, 2*samplefixture.GiB - (2*samplefixture.GiB)/10, false},
		{"small limit just below ten percent", 2 * samplefixture.GiB, 2*samplefixture.GiB - (2*samplefixture.GiB)/10 + 1, true},
		{"usage above limit saturates", samplefixture.GiB, 2 * samplefixture.GiB, true},
		{"idle level", 16 * samplefixture.GiB, 0, false},
	}
	for _, tc := range cases {
		if got := cgroupmemory.HeadroomLow(tc.limit, tc.usage); got != tc.want {
			t.Errorf("%s: headroomLow = %v, want %v", tc.name, got, tc.want)
		}
	}
}
