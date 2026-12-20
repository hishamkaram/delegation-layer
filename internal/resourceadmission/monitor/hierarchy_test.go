package monitor

import (
	"context"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
)

func TestCgroupMemoryNeedsLowHeadroomAndTargetPSIForThreeIntervals(t *testing.T) {
	cases := []struct {
		name  string
		psi   []measurement.Reading[uint64]
		ws    func(int) uint64
		want  resourceadmission.Status
		basis resourceadmission.Basis
	}{
		{"low headroom and 1 percent stall", samplefixture.PSISeries(samplefixture.OnePercentStall), samplefixture.Constant(2*samplefixture.GiB - 100<<20), resourceadmission.StatusPressure, resourceadmission.BasisSustained},
		{"low headroom without stall", samplefixture.PSISeries(0), samplefixture.Constant(2*samplefixture.GiB - 100<<20), resourceadmission.StatusClear, ""},
		{"stall just under 1 percent", samplefixture.PSISeries(samplefixture.OnePercentStall - 1), samplefixture.Constant(2*samplefixture.GiB - 100<<20), resourceadmission.StatusClear, ""},
		{"stall with ample headroom (cache-heavy)", samplefixture.PSISeries(samplefixture.OnePercentStall), samplefixture.Constant(samplefixture.GiB / 4), resourceadmission.StatusClear, ""},
		{"headroom recovers on the last interval", samplefixture.PSISeries(samplefixture.OnePercentStall), func(i int) uint64 {
			if i == 3 {
				return samplefixture.GiB / 4
			}
			return 2*samplefixture.GiB - 100<<20
		}, resourceadmission.StatusClear, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checker, _, _ := newTestChecker(t, samplefixture.MemoryTicks(tc.psi, tc.ws))
			got, err := checker.Check(context.Background(), resolvers.Steady())
			if err != nil || got.Status() != tc.want {
				t.Fatalf("status = %s err = %v, want %s", got.Status(), err, tc.want)
			}
			if tc.want == resourceadmission.StatusPressure && assessmentview.Pressures(got)[resourceadmission.MetricCgroupMemory] != tc.basis {
				t.Fatalf("pressures = %v, want sustained cgroup memory", got.Pressures())
			}
		})
	}
}

func missingPSI() []measurement.Reading[uint64] {
	psi := make([]measurement.Reading[uint64], 4)
	for i := range psi {
		psi[i] = measurement.Unobserved[uint64](resourceadmission.ReasonPressureUnavailable)
	}
	return psi
}

func checkMemory(t *testing.T, ticks []measurement.Snapshot) resourceadmission.Assessment {
	t.Helper()
	checker, _, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCgroupMemoryLowHeadroomWithoutPSIIsUnknown(t *testing.T) {
	got := checkMemory(t, samplefixture.MemoryTicks(missingPSI(), samplefixture.Constant(2*samplefixture.GiB-100<<20)))
	if got.Status() != resourceadmission.StatusUnknown || assessmentview.Unavailable(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.ReasonPressureUnavailable {
		t.Fatalf("status = %s unavailable = %v, want unknown pressure_unavailable", got.Status(), got.Unavailable())
	}
}

func TestCgroupMemoryAmpleHeadroomWithoutPSIStaysUnknown(t *testing.T) {
	got := checkMemory(t, samplefixture.MemoryTicks(missingPSI(), samplefixture.Constant(samplefixture.GiB/4)))
	if got.Status() != resourceadmission.StatusUnknown || assessmentview.Unavailable(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.ReasonPressureUnavailable {
		t.Fatalf("status = %s unavailable = %v, want unknown: a constrained level with no PSI is a coverage gap",
			got.Status(), got.Unavailable())
	}
}

func TestCgroupMemoryUnconstrainedDoesNotNeedPSI(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	psi := missingPSI()
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(psi[i], measurement.CgroupLevel{Path: "level", Memory: measurement.Observed(measurement.LevelMemory{}), CPU: measurement.Observed(measurement.LevelCPU{})})
	}
	got := checkMemory(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	if got.Status() != resourceadmission.StatusClear {
		t.Fatalf("status = %s, want clear", got.Status())
	}
}

func TestCgroupMemoryUnreadableLevelWithHealthyPSIStaysUnknown(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	stall := samplefixture.PSISeries(0)
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(stall[i], measurement.CgroupLevel{Path: "level", Memory: measurement.Unobserved[measurement.LevelMemory](resourceadmission.ReasonMalformed), CPU: measurement.Observed(measurement.LevelCPU{})})
	}
	got := checkMemory(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	if assessmentview.Unavailable(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.ReasonMalformed {
		t.Fatalf("unavailable = %v, want malformed retained", got.Unavailable())
	}
}

func TestHiddenAncestorsKeepACoverageWarningWithoutRefusing(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	psi := samplefixture.PSISeries(0)
	for i := range samples {
		sample := samplefixture.CgroupAt(psi[i], samplefixture.MemoryLevel(64*samplefixture.GiB, samplefixture.GiB), samplefixture.QuotaLevel(2, 0))
		sample.Value.HiddenAncestors = true
		samples[i] = sample
	}
	checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil || got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s err = %v, want unknown", got.Status(), err)
	}
	want := map[resourceadmission.Metric]resourceadmission.Reason{resourceadmission.MetricCgroupCPU: resourceadmission.ReasonScopeUnresolved, resourceadmission.MetricCgroupMemory: resourceadmission.ReasonScopeUnresolved}
	if !reflect.DeepEqual(assessmentview.Unavailable(got), want) {
		t.Fatalf("unavailable = %v, want both cgroup metrics", got.Unavailable())
	}
}

func TestUntargetedPlatformNeverCallsTheResolver(t *testing.T) {
	checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
	obs.untargeted = true
	resolver := resolvers.Func(func(context.Context) (resourceadmission.Target, error) {
		t.Fatal("the resolver must not be called on a platform without target metrics")
		return resourceadmission.Target{}, resolvers.ErrResolver
	})
	got, err := checker.Check(context.Background(), resolver)
	if err != nil || got.Status() != resourceadmission.StatusClear || got.Scope() != (resourceadmission.Scope{}) {
		t.Fatalf("status = %s err = %v scope = %+v, want clear without a target", got.Status(), err, got.Scope())
	}
	if scope, err := checker.Scope(context.Background(), resolver); err != nil || scope != (resourceadmission.Scope{}) {
		t.Fatalf("scope = %+v err = %v, want zero", scope, err)
	}
}

func TestCgroupMemoryAnyConstrainedAncestorCounts(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	psi := samplefixture.PSISeries(samplefixture.OnePercentStall)
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(psi[i], samplefixture.MemoryLevel(64*samplefixture.GiB, samplefixture.GiB), samplefixture.MemoryLevel(2*samplefixture.GiB, 2*samplefixture.GiB-100<<20))
	}
	checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil || assessmentview.Pressures(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.BasisSustained {
		t.Fatalf("pressures = %v err = %v, want the tight ancestor to count", got.Pressures(), err)
	}
}

func TestCgroupMemoryHighIsAdvisoryOnly(t *testing.T) {
	level := measurement.CgroupLevel{
		Path: "level",
		Memory: measurement.Observed(measurement.LevelMemory{
			High:       measurement.Limit{Bytes: 2 * samplefixture.GiB, Set: true},
			WorkingSet: 2*samplefixture.GiB - 100<<20,
		}),
		CPU: measurement.Observed(measurement.LevelCPU{}),
	}
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	psi := samplefixture.PSISeries(samplefixture.OnePercentStall)
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(psi[i], level)
	}
	checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil || got.Status() != resourceadmission.StatusClear {
		t.Fatalf("status = %s err = %v, want clear: memory.high never refuses", got.Status(), err)
	}
	if !reflect.DeepEqual(got.Advisories(), []resourceadmission.Advisory{resourceadmission.AdvisoryMemoryHighNear}) {
		t.Fatalf("advisories = %v, want memory.high advisory", got.Advisories())
	}
}

func TestCgroupCPUPairsAncestorUsageWithAncestorCapacity(t *testing.T) {
	cases := []struct {
		name         string
		usagePerTick uint64
		want         resourceadmission.Status
	}{
		{"siblings saturate the quota", 1_960_000, resourceadmission.StatusPressure},
		{"exactly at threshold", 1_900_000, resourceadmission.StatusPressure},
		{"below threshold", 1_899_999, resourceadmission.StatusClear},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			samples := make([]measurement.Reading[measurement.CgroupSample], 4)
			for i := range samples {
				samples[i] = samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.QuotaLevel(2, uint64(i)*tc.usagePerTick))
			}
			checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
			got, err := checker.Check(context.Background(), resolvers.Steady())
			if err != nil || got.Status() != tc.want {
				t.Fatalf("status = %s err = %v, want %s", got.Status(), err, tc.want)
			}
			if tc.want == resourceadmission.StatusPressure && assessmentview.Pressures(got)[resourceadmission.MetricCgroupCPU] != resourceadmission.BasisSustained {
				t.Fatalf("pressures = %v, want cgroup cpu", got.Pressures())
			}
		})
	}
}

func TestCgroupUsageResetIsUnknown(t *testing.T) {
	usage := []uint64{0, 2 * samplefixture.CPUSecond, 1, 4 * samplefixture.CPUSecond}
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.QuotaLevel(2, usage[i]))
	}
	checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil || assessmentview.Unavailable(got)[resourceadmission.MetricCgroupCPU] != resourceadmission.ReasonCounterReset {
		t.Fatalf("unavailable = %v err = %v, want counter_reset", got.Unavailable(), err)
	}
}

func TestCgroupPathChangeBetweenTicksInvalidatesTheSequence(t *testing.T) {
	psi := samplefixture.PSISeries(samplefixture.OnePercentStall)
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(psi[i], samplefixture.MemoryLevel(2*samplefixture.GiB, 2*samplefixture.GiB-100<<20))
	}
	moved := samples[2].Value
	moved.Path = "/other.scope"
	samples[2] = measurement.Observed(moved)
	checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil || got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s err = %v, want unknown", got.Status(), err)
	}
	if assessmentview.Unavailable(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.ReasonTargetChanged {
		t.Fatalf("unavailable = %v, want target_changed", got.Unavailable())
	}
}

func TestTargetChangeAcrossTheIntervalInvalidatesTargetMetricsOnly(t *testing.T) {
	changed := resourceadmission.Target{Identity: "daemon-1:start-8", PID: 4242}
	cases := map[string]*resolvers.Sequence{
		"identity changed": resolvers.New([]resourceadmission.Target{resolvers.Target(), changed}, nil),
		"pid changed":      resolvers.New([]resourceadmission.Target{resolvers.Target(), {Identity: resolvers.Target().Identity, PID: 9}}, nil),
		"lookup failed":    resolvers.New([]resourceadmission.Target{resolvers.Target(), resolvers.Target()}, []error{nil, resolvers.ErrResolver}),
	}
	reasons := map[string]resourceadmission.Reason{
		"identity changed": resourceadmission.ReasonTargetChanged,
		"pid changed":      resourceadmission.ReasonTargetChanged,
		"lookup failed":    resourceadmission.ReasonTargetUnavailable,
	}
	for name, resolver := range cases {
		t.Run(name, func(t *testing.T) {
			psi := samplefixture.PSISeries(samplefixture.OnePercentStall)
			samples := make([]measurement.Reading[measurement.CgroupSample], 4)
			for i := range samples {
				samples[i] = samplefixture.CgroupAt(psi[i], samplefixture.MemoryLevel(2*samplefixture.GiB, 2*samplefixture.GiB-100<<20))
			}
			ticks := samplefixture.WithCgroup(samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99)), samples...)
			checker, _, _ := newTestChecker(t, ticks)
			got, err := checker.Check(context.Background(), resolver)
			if err != nil {
				t.Fatal(err)
			}
			if assessmentview.Pressures(got)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained {
				t.Fatalf("pressures = %v, want host cpu to stand", got.Pressures())
			}
			if _, stillPressured := assessmentview.Pressures(got)[resourceadmission.MetricCgroupMemory]; stillPressured {
				t.Fatalf("pressures = %v, want the stale cgroup pressure dropped", got.Pressures())
			}
			if assessmentview.Unavailable(got)[resourceadmission.MetricCgroupMemory] != reasons[name] {
				t.Fatalf("unavailable = %v, want %s", got.Unavailable(), reasons[name])
			}
		})
	}
}

func TestHiddenAncestorsStillRefuseOnVisiblePressure(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	psi := samplefixture.PSISeries(samplefixture.OnePercentStall)
	for i := range samples {
		sample := samplefixture.CgroupAt(psi[i], samplefixture.MemoryLevel(2*samplefixture.GiB, 2*samplefixture.GiB-100<<20))
		sample.Value.HiddenAncestors = true
		samples[i] = sample
	}
	got := checkMemory(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
	if assessmentview.Pressures(got)[resourceadmission.MetricCgroupMemory] != resourceadmission.BasisSustained {
		t.Fatalf("pressures = %v, want visible pressure to refuse despite the coverage gap", got.Pressures())
	}
}
