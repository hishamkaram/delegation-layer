package resourceadmission_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/diagnosticfixture"
)

func TestHostCPUDiagnosticsAreImmutableAndDoNotOwnTheVerdict(t *testing.T) {
	source := diagnosticfixture.HostCPU()
	findings := resourceadmission.Findings{Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}}, HostCPU: source}
	assessment := resourceadmission.NewAssessment(time.Time{}, resourceadmission.Scope{}, findings)
	want := assessment.HostCPUDiagnostics()
	source.CounterUnit = resourceadmission.CPUCounterSeconds
	*source.Intervals[0].BusyDelta = 3
	*source.Intervals[0].TotalDelta = 4
	*source.Intervals[0].BusyFraction = 0.75
	source.Intervals[0].Classification = resourceadmission.CPUIntervalClear
	source.Intervals = append(source.Intervals, resourceadmission.HostCPUInterval{})
	returned := assessment.HostCPUDiagnostics()
	returned.BusyThreshold = 0
	*returned.Intervals[0].BusyDelta = 0
	*returned.Intervals[0].TotalDelta = 0
	*returned.Intervals[0].BusyFraction = 0
	returned.Intervals[0].Classification = resourceadmission.CPUIntervalUnavailable
	if got := assessment.HostCPUDiagnostics(); !reflect.DeepEqual(got, want) {
		t.Fatalf("evidence mutated through input/output: got=%+v want=%+v", got, want)
	}
	without := findings
	without.HostCPU = nil
	plain := resourceadmission.NewAssessment(time.Time{}, resourceadmission.Scope{}, without)
	if assessment.Status() != plain.Status() || !reflect.DeepEqual(assessment.Pressures(), plain.Pressures()) ||
		!reflect.DeepEqual(assessment.Unavailable(), plain.Unavailable()) {
		t.Fatal("diagnostic evidence changed the admission findings")
	}
}

func TestHostCPUDiagnosticsRejectUnsafeOrUnboundedEvidence(t *testing.T) {
	const secret = "/private/cpu-canary PID=4242 TOKEN=cpu-secret"
	for name, mutate := range map[string]func(*resourceadmission.HostCPUDiagnostics){
		"unit canary": func(d *resourceadmission.HostCPUDiagnostics) {
			d.CounterUnit = resourceadmission.CPUCounterUnit(secret)
		},
		"classification canary": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals[0].Classification = resourceadmission.CPUIntervalClassification(secret)
		},
		"reason canary": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals[0].Classification = resourceadmission.CPUIntervalUnavailable
			d.Intervals[0].BusyFraction = nil
			d.Intervals[0].UnavailableReason = resourceadmission.Reason(secret)
		},
		"nan delta": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals[0].BusyDelta = diagnosticfixture.Number(math.NaN())
		},
		"infinite delta": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals[0].TotalDelta = diagnosticfixture.Number(math.Inf(1))
		},
		"invalid fraction": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals[0].BusyFraction = diagnosticfixture.Number(1.01)
		},
		"missing fraction":  func(d *resourceadmission.HostCPUDiagnostics) { d.Intervals[0].BusyFraction = nil },
		"negative elapsed":  func(d *resourceadmission.HostCPUDiagnostics) { d.Intervals[0].ElapsedMilliseconds = -1 },
		"changed threshold": func(d *resourceadmission.HostCPUDiagnostics) { d.BusyThreshold = 0.5 },
		"changed streak":    func(d *resourceadmission.HostCPUDiagnostics) { d.RequiredStreak = 2 },
		"empty intervals":   func(d *resourceadmission.HostCPUDiagnostics) { d.Intervals = nil },
		"too many intervals": func(d *resourceadmission.HostCPUDiagnostics) {
			d.Intervals = []resourceadmission.HostCPUInterval{d.Intervals[0], d.Intervals[0], d.Intervals[0], d.Intervals[0]}
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := diagnosticfixture.HostCPU()
			mutate(source)
			assessment := resourceadmission.NewAssessment(time.Time{}, resourceadmission.Scope{}, resourceadmission.Findings{Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}}, HostCPU: source})
			if assessment.Status() != resourceadmission.StatusPressure || assessment.HostCPUDiagnostics() != nil {
				t.Fatalf("invalid optional evidence changed verdict or escaped: %+v", assessment)
			}
			encoded, err := json.Marshal(assessment.HostCPUDiagnostics())
			if err != nil || strings.Contains(string(encoded), secret) {
				t.Fatalf("unsafe evidence escaped: %s err=%v", encoded, err)
			}
		})
	}
}
