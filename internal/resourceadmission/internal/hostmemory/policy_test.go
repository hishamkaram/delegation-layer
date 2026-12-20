package hostmemory_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestClassifyAvailableBoundaries(t *testing.T) {
	const total = 16 * samplefixture.GiB
	cases := []struct {
		name      string
		total     uint64
		available uint64
		want      verdict.State
	}{
		{"at reserve is clear", total, samplefixture.GiB, verdict.StateClear},
		{"one byte under reserve is hot", total, samplefixture.GiB - 1, verdict.StateHot},
		{"at half reserve is hot", total, samplefixture.GiB / 2, verdict.StateHot},
		{"one byte under half reserve is critical", total, samplefixture.GiB/2 - 1, verdict.StateCritical},
		{"small host uses ten percent", 2 * samplefixture.GiB, 2*samplefixture.GiB/10 - 1, verdict.StateHot},
		{"zero total is not judged", 0, 0, verdict.StateUnknown},
		{"available above total is invalid", total, total + 1, verdict.StateUnknown},
	}
	for _, tc := range cases {
		if got := hostmemory.Available(tc.total, tc.available).State; got != tc.want {
			t.Errorf("%s: state = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestClassifyVMPressure(t *testing.T) {
	cases := []struct {
		level measurement.VMPressure
		want  verdict.State
	}{
		{measurement.VMPressureNormal, verdict.StateClear},
		{measurement.VMPressureWarning, verdict.StateHot},
		{measurement.VMPressureCritical, verdict.StateCritical},
		{0, verdict.StateUnknown},
		{3, verdict.StateUnknown},
		{8, verdict.StateUnknown},
	}
	for _, tc := range cases {
		if got := hostmemory.VM(tc.level).State; got != tc.want {
			t.Errorf("level %d: state = %d, want %d", tc.level, got, tc.want)
		}
	}
}

func TestHostMemoryOutcomeIgnoresAvailableMemoryOnMac(t *testing.T) {
	r := measurement.Observed(measurement.HostMemory{Source: measurement.MemorySourceVMPressure, Total: 16 * samplefixture.GiB, Available: 0, VM: measurement.VMPressureNormal})
	if got := hostmemory.Classify(r).State; got != verdict.StateClear {
		t.Fatalf("state = %d, want clear: available memory is not a macOS rule", got)
	}
}
