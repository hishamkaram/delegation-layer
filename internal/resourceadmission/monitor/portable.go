//go:build !linux

package monitor

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cpustat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/memstat"
)

// noCgroup and noCgroupPath serve platforms without cgroups, where the
// target-specific metrics do not exist and are never reported.
func noCgroup(*resourceadmission.Target) measurement.Reading[measurement.CgroupSample] {
	return measurement.NotApplicable[measurement.CgroupSample]()
}

func noCgroupPath(resourceadmission.Target) measurement.Reading[string] {
	return measurement.Observed("")
}

func newNativeObserver() composedObserver {
	return composedObserver{
		cpu:        cpustat.Read,
		memory:     memstat.Read,
		cgroup:     noCgroup,
		cgroupPath: noCgroupPath,
	}
}
