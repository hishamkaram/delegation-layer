package quotacpu_test

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
)

func TestZeroQuotaCapacityIsInvalidNotInfiniteBusy(t *testing.T) {
	prev := measurement.Observed(measurement.LevelCPU{HasQuota: true, QuotaCPUs: 0, UsageUS: 0})
	cur := measurement.Observed(measurement.LevelCPU{HasQuota: true, QuotaCPUs: 0, UsageUS: 500})
	if got := quotacpu.Level(prev, cur, time.Second); got.Reason != resourceadmission.ReasonMalformed {
		t.Fatalf("outcome = %+v, want malformed", got)
	}
}

func TestCPUCapacityIsTheTighterOfQuotaAndCpuset(t *testing.T) {
	cases := []struct {
		name string
		in   measurement.LevelCPU
		want float64
		ok   bool
	}{
		{"unconstrained", measurement.LevelCPU{}, 0, false},
		{"quota only", measurement.LevelCPU{QuotaCPUs: 1.5, HasQuota: true}, 1.5, true},
		{"cpuset only", measurement.LevelCPU{CPUSetCPUs: 4}, 4, true},
		{"quota tighter", measurement.LevelCPU{QuotaCPUs: 2, HasQuota: true, CPUSetCPUs: 8}, 2, true},
		{"cpuset tighter", measurement.LevelCPU{QuotaCPUs: 8, HasQuota: true, CPUSetCPUs: 2}, 2, true},
	}
	for _, tc := range cases {
		got, ok := quotacpu.Capacity(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: capacity = %v %v, want %v %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLevelCPUOutcomeConstraintAppearingMidRunIsUnknown(t *testing.T) {
	prev := measurement.Observed(measurement.LevelCPU{})
	cur := measurement.Observed(measurement.LevelCPU{QuotaCPUs: 1, HasQuota: true, UsageUS: 5})
	if got := quotacpu.Level(prev, cur, time.Second); got.Reason != resourceadmission.ReasonTargetChanged {
		t.Fatalf("outcome = %+v, want target_changed", got)
	}
}
