package hostcpu_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/diagnosticfixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestHostCPUIntervalEvidenceKeepsInvalidNumbersAbsent(t *testing.T) {
	at := func(busy, total float64) measurement.Reading[measurement.CPUCounters] {
		return measurement.Observed(measurement.CPUCounters{Busy: busy, Total: total})
	}
	for _, testCase := range []struct {
		name      string
		prev, cur measurement.Reading[measurement.CPUCounters]
		reason    resourceadmission.Reason
		busy      *float64
		total     *float64
	}{
		{"not a number", at(0, 0), at(math.NaN(), 100), resourceadmission.ReasonMalformed, nil, nil},
		{"infinite", at(0, 0), at(1, math.Inf(1)), resourceadmission.ReasonMalformed, nil, nil},
		{"busy reset", at(95, 100), at(5, 200), resourceadmission.ReasonCounterReset, diagnosticfixture.Number(-90), diagnosticfixture.Number(100)},
		{"total reset", at(5, 100), at(6, 90), resourceadmission.ReasonCounterReset, diagnosticfixture.Number(1), diagnosticfixture.Number(-10)},
		{"no progress", at(5, 100), at(5, 100), resourceadmission.ReasonNoElapsedTime, diagnosticfixture.Number(0), diagnosticfixture.Number(0)},
		{"invalid delta", at(0, 100), at(9, 102), resourceadmission.ReasonMalformed, diagnosticfixture.Number(9), diagnosticfixture.Number(2)},
		{"missing current", at(0, 0), measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable), resourceadmission.ReasonUnreadable, nil, nil},
		{"missing baseline", measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonDeadline), at(95, 100), resourceadmission.ReasonDeadline, nil, nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			result := hostcpu.Evaluate(testCase.prev, testCase.cur)
			interval := hostcpu.Interval(1234*time.Millisecond, result)
			want := resourceadmission.HostCPUInterval{ElapsedMilliseconds: 1234, BusyDelta: testCase.busy, TotalDelta: testCase.total, BusyFraction: nil, Classification: resourceadmission.CPUIntervalUnavailable, UnavailableReason: testCase.reason}
			if !reflect.DeepEqual(interval, want) || result.Outcome.State != verdict.StateUnknown {
				t.Fatalf("interval=%+v outcome=%+v want=%+v", interval, result.Outcome, want)
			}
			if _, err := json.Marshal(interval); err != nil {
				t.Fatalf("unavailable evidence must stay JSON-safe: %v", err)
			}
		})
	}
}
