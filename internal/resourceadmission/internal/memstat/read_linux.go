//go:build linux

package memstat

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/mem"
)

// Kernel file roots handed to gopsutil explicitly so an inherited HOST_PROC
// or HOST_SYS can never redirect a reading to a fake host.
const (
	procRoot = "/proc"
	sysRoot  = "/sys"
)

func kernelContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, common.EnvKey, common.EnvMap{
		common.HostProcEnvKey: procRoot,
		common.HostSysEnvKey:  sysRoot,
	})
}

// Read reads /proc/meminfo. MemAvailable is the kernel's estimate
// of memory available without swapping.
func Read(ctx context.Context) measurement.Reading[measurement.HostMemory] {
	vm, err := mem.VirtualMemoryWithContext(kernelContext(ctx))
	if err != nil || vm == nil {
		return measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	}
	return measurement.Observed(measurement.HostMemory{Source: measurement.MemorySourceAvailable, Total: vm.Total, Available: vm.Available})
}
