//go:build linux

package quotastat

import (
	"io/fs"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
)

// Read reads one level's quota and cpuset. Usage is read only for a
// constrained level; an absent file means that controller is not enabled.
func Read(fsys fs.FS, dir string) measurement.Reading[measurement.LevelCPU] {
	var cpuLevel measurement.LevelCPU
	maxText, present, err := kernel.Text(fsys, path.Join(dir, "cpu.max"))
	if err != nil {
		return measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonUnreadable)
	}
	if present {
		if cpuLevel.QuotaCPUs, cpuLevel.HasQuota, err = cgroup.ParseCPUMax(maxText); err != nil {
			return measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonMalformed)
		}
	}
	setText, present, err := kernel.Text(fsys, path.Join(dir, "cpuset.cpus.effective"))
	if err != nil {
		return measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonUnreadable)
	}
	if present {
		if cpuLevel.CPUSetCPUs, err = cgroup.ParseCPUSet(setText); err != nil {
			return measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonMalformed)
		}
	}
	if _, constrained := quotacpu.Capacity(cpuLevel); !constrained {
		return measurement.Observed(cpuLevel)
	}
	if cpuLevel.UsageUS, err = kernel.Keyed(fsys, dir, "cpu.stat", "usage_usec"); err != nil {
		return measurement.Unobserved[measurement.LevelCPU](kernel.Reason(err))
	}
	return measurement.Observed(cpuLevel)
}
