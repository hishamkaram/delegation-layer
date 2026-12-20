package resourceadmission

import (
	"testing"
	"time"
)

func TestAssessmentStatusPrecedence(t *testing.T) {
	pressure := []Pressure{{Metric: MetricHostCPU, Basis: BasisSustained}}
	missing := []Unavailable{{Metric: MetricHostMemory, Reason: ReasonUnreadable}}
	cases := []struct {
		name     string
		findings Findings
		want     Status
	}{
		{"nothing", Findings{}, StatusClear},
		{"advisory only", Findings{Advisories: []Advisory{AdvisoryMemoryHighNear}}, StatusClear},
		{"missing only", Findings{Unavailable: missing}, StatusUnknown},
		{"pressure only", Findings{Pressures: pressure}, StatusPressure},
		{"pressure beats missing", Findings{Pressures: pressure, Unavailable: missing}, StatusPressure},
	}
	for _, tc := range cases {
		if got := NewAssessment(time.Time{}, Scope{}, tc.findings).Status(); got != tc.want {
			t.Errorf("%s: status = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestAssessmentIsImmutable(t *testing.T) {
	input := Findings{Pressures: []Pressure{{Metric: MetricHostCPU, Basis: BasisSustained}}}
	a := NewAssessment(time.Time{}, Scope{}, input)
	input.Pressures[0].Metric = MetricHostMemory
	a.Pressures()[0].Metric = MetricCgroupCPU
	if got := a.Pressures()[0].Metric; got != MetricHostCPU {
		t.Fatalf("metric = %s, want the stored value untouched", got)
	}
}

func TestAssessmentReusableWithinFiveSecondsForTheSameScope(t *testing.T) {
	observedAt := time.Unix(100, 0)
	scope := Scope{TargetIdentity: "a", Cgroup: "/x"}
	a := NewAssessment(observedAt, scope, Findings{})
	cases := []struct {
		name  string
		now   time.Time
		scope Scope
		want  bool
	}{
		{"same instant", observedAt, scope, true},
		{"edge of window", observedAt.Add(5 * time.Second), scope, true},
		{"just past window", observedAt.Add(5*time.Second + time.Nanosecond), scope, false},
		{"clock went backwards", observedAt.Add(-time.Nanosecond), scope, false},
		{"target changed", observedAt, Scope{TargetIdentity: "b", Cgroup: "/x"}, false},
		{"cgroup membership changed", observedAt, Scope{TargetIdentity: "a", Cgroup: "/y"}, false},
	}
	for _, tc := range cases {
		if got := a.Reusable(tc.now, tc.scope); got != tc.want {
			t.Errorf("%s: Reusable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestZeroAssessmentIsUnknownNeverHealthy(t *testing.T) {
	var zero Assessment
	if zero.Status() != StatusUnknown {
		t.Fatalf("status = %s, want unknown for an assessment that was never observed", zero.Status())
	}
	if zero.Reusable(time.Time{}, Scope{}) {
		t.Fatal("a zero assessment must never be reusable")
	}
}
