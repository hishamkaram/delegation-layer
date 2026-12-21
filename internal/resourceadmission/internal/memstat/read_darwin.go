//go:build darwin

package memstat

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"

	"golang.org/x/sys/unix"
)

// Read reads the kernel's VM pressure level: 1 normal, 2 warning,
// 4 critical. Available memory is not used on macOS.
func Read(context.Context) measurement.Reading[measurement.HostMemory] {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	}
	return measurement.Observed(measurement.HostMemory{Source: measurement.MemorySourceVMPressure, VM: measurement.VMPressure(level)})
}
