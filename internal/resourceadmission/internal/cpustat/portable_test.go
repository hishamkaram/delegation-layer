//go:build !linux

package cpustat

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"

	"github.com/shirou/gopsutil/v4/cpu"
)

func TestCountersFromExcludesGuestIdleAndIowait(t *testing.T) {
	got := countersFrom(cpu.TimesStat{
		User: 10, System: 5, Idle: 70, Nice: 1, Iowait: 8, Irq: 1, Softirq: 2, Steal: 3,
		Guest: 4, GuestNice: 2,
	})
	want := measurement.CPUCounters{Busy: 22, Total: 100}
	if got != want {
		t.Fatalf("counters = %+v, want %+v", got, want)
	}
}

func TestReadHostCPUAdvances(t *testing.T) {
	first := Read(context.Background())
	second := Read(context.Background())
	if !first.OK || !second.OK {
		t.Skipf("host cpu unavailable on this platform: %s %s", first.Failure(), second.Failure())
	}
	if second.Value.Total < first.Value.Total || second.Value.Busy < first.Value.Busy {
		t.Fatalf("counters went backwards: %+v then %+v", first.Value, second.Value)
	}
}
