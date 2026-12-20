package monitor

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestComposedObserverCombinesReaders(t *testing.T) {
	var gotTarget *resourceadmission.Target
	obs := composedObserver{
		cpu: func(context.Context) measurement.Reading[measurement.CPUCounters] {
			return measurement.Observed(measurement.CPUCounters{Busy: 1, Total: 2})
		},
		memory: func(context.Context) measurement.Reading[measurement.HostMemory] {
			return samplefixture.VMMemory(measurement.VMPressureNormal)
		},
		cgroup: func(target *resourceadmission.Target) measurement.Reading[measurement.CgroupSample] {
			gotTarget = target
			return measurement.NotApplicable[measurement.CgroupSample]()
		},
		cgroupPath: func(target resourceadmission.Target) measurement.Reading[string] {
			return measurement.Observed(target.CgroupPath)
		},
	}
	target := resourceadmission.Target{Identity: "i", CgroupPath: "/x"}
	snap := obs.observe(context.Background(), &target)
	if !snap.CPU.OK || !snap.Memory.OK || !snap.Cgroup.Skipped() {
		t.Fatalf("snapshot = %+v", snap)
	}
	if gotTarget != &target {
		t.Fatal("the target must reach the cgroup reader unchanged")
	}
	if got := obs.membership(context.Background(), target); got.Value != "/x" {
		t.Fatalf("membership = %+v", got)
	}
}

func TestZeroReadingIsUnavailableNeverHealthy(t *testing.T) {
	var zero measurement.Snapshot
	if hostmemory.Classify(zero.Memory).State != verdict.StateUnknown {
		t.Fatal("a zero memory reading must be unknown")
	}
	if hostcpu.Evaluate(zero.CPU, zero.CPU).Outcome.State != verdict.StateUnknown {
		t.Fatal("a zero cpu reading must be unknown")
	}
}
