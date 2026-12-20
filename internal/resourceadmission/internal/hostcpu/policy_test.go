package hostcpu_test

import (
	"math"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestHostCPUOutcome(t *testing.T) {
	at := func(busy, total float64) measurement.Reading[measurement.CPUCounters] {
		return measurement.Observed(measurement.CPUCounters{Busy: busy, Total: total})
	}
	cases := []struct {
		name      string
		prev, cur measurement.Reading[measurement.CPUCounters]
		want      verdict.State
		reason    resourceadmission.Reason
	}{
		{"busy at threshold", at(0, 0), at(95, 100), verdict.StateHot, ""},
		{"busy under threshold", at(10, 20), at(104, 120), verdict.StateClear, ""},
		{"idle", at(5, 10), at(5, 110), verdict.StateClear, ""},
		{"zero total delta", at(5, 10), at(5, 10), verdict.StateUnknown, resourceadmission.ReasonNoElapsedTime},
		{"total went backwards", at(5, 10), at(5, 9), verdict.StateUnknown, resourceadmission.ReasonCounterReset},
		{"busy went backwards", at(5, 10), at(4, 20), verdict.StateUnknown, resourceadmission.ReasonCounterReset},
		{"current missing", at(0, 0), measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonMalformed), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"baseline missing", measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable), at(1, 1), verdict.StateUnknown, resourceadmission.ReasonUnreadable},
		{"zero value reading is not healthy", measurement.Reading[measurement.CPUCounters]{}, at(1, 1), verdict.StateUnknown, resourceadmission.ReasonUnreadable},
		{"skipped", measurement.NotApplicable[measurement.CPUCounters](), measurement.NotApplicable[measurement.CPUCounters](), verdict.StateSkipped, ""},
		{"busy above total", at(0, 0), at(11, 10), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"baseline busy above total", at(11, 10), at(12, 20), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"busy delta above total delta", at(0, 10), at(9, 12), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"nan", at(0, 0), at(math.NaN(), 10), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"infinite total", at(0, 0), at(5, math.Inf(1)), verdict.StateUnknown, resourceadmission.ReasonMalformed},
		{"negative", at(0, 0), at(-1, 10), verdict.StateUnknown, resourceadmission.ReasonMalformed},
	}
	for _, tc := range cases {
		got := hostcpu.Evaluate(tc.prev, tc.cur).Outcome
		if got.State != tc.want || got.Reason != tc.reason {
			t.Errorf("%s: outcome = %+v, want state %d reason %q", tc.name, got, tc.want, tc.reason)
		}
	}
}
