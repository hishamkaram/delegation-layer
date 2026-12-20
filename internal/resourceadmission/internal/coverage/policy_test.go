package coverage_test

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroupmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/coverage"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
)

func TestCgroupPairRefusesMismatchedOrInstantSamples(t *testing.T) {
	a := samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.MemoryLevel(samplefixture.GiB, 0))
	other := samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.MemoryLevel(samplefixture.GiB, 0))
	moved := other.Value
	moved.Path = "/elsewhere"
	deeper := other.Value
	deeper.Levels = append(append([]measurement.CgroupLevel(nil), deeper.Levels...), samplefixture.MemoryLevel(samplefixture.GiB, 0))
	cases := []struct {
		name      string
		prev, cur measurement.Reading[measurement.CgroupSample]
		elapsed   time.Duration
		want      resourceadmission.Reason
	}{
		{"different path", a, measurement.Observed(moved), time.Second, resourceadmission.ReasonTargetChanged},
		{"different depth", a, measurement.Observed(deeper), time.Second, resourceadmission.ReasonTargetChanged},
		{"no elapsed time", a, other, 0, resourceadmission.ReasonNoElapsedTime},
		{"current unobserved", a, measurement.Unobserved[measurement.CgroupSample](resourceadmission.ReasonScopeUnresolved), time.Second, resourceadmission.ReasonScopeUnresolved},
		{"baseline unobserved", measurement.Unobserved[measurement.CgroupSample](resourceadmission.ReasonCgroupUnsupported), a, time.Second, resourceadmission.ReasonCgroupUnsupported},
	}
	for _, tc := range cases {
		got, ok := coverage.Pair(tc.prev, tc.cur, tc.elapsed)
		if ok || got.Reason != tc.want {
			t.Errorf("%s: outcome = %+v ok = %v, want reason %q", tc.name, got, ok, tc.want)
		}
	}
}

func TestSubMicrosecondIntervalsAreNotJudged(t *testing.T) {
	a := samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.MemoryLevel(samplefixture.GiB, 0), samplefixture.QuotaLevel(1, 0))
	b := samplefixture.CgroupAt(measurement.Observed(uint64(10_000)), samplefixture.MemoryLevel(samplefixture.GiB, 0), samplefixture.QuotaLevel(1, 1000))
	for _, elapsed := range []time.Duration{0, -time.Second, 999 * time.Nanosecond} {
		if got := quotacpu.Group(a, b, elapsed); got.Reason != resourceadmission.ReasonNoElapsedTime {
			t.Errorf("cpu at %v = %+v, want no_elapsed_time", elapsed, got)
		}
		if got := cgroupmemory.Group(a, b, elapsed); got.Reason != resourceadmission.ReasonNoElapsedTime {
			t.Errorf("memory at %v = %+v, want no_elapsed_time", elapsed, got)
		}
		if got := cgroupmemory.PSI(a.Value.PSIStallUS, b.Value.PSIStallUS, elapsed); got.Reason != resourceadmission.ReasonNoElapsedTime {
			t.Errorf("psi at %v = %+v, want no_elapsed_time", elapsed, got)
		}
	}
}
