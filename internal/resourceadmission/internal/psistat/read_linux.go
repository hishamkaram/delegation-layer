//go:build linux

package psistat

import (
	"io/fs"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgrouppath"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

const (
	HostPressure   = "proc/pressure/memory"
	nonRootMarker  = "cgroup.events"
	memoryPressure = "memory.pressure"
)

// Read reads the target cgroup's own memory.pressure. Only the real cgroup
// root, which has no pressure file and no cgroup.events, uses the host-wide
// /proc/pressure/memory; a namespace root is a real cgroup and keeps its own.
func Read(fsys fs.FS, where cgrouppath.Location) measurement.Reading[uint64] {
	if where.MemoryOutside {
		return measurement.Unobserved[uint64](resourceadmission.ReasonCgroupUnsupported)
	}
	text, present, err := kernel.Text(fsys, path.Join(where.Dir, memoryPressure))
	if err == nil && !present && isRealRoot(fsys, where) {
		text, present, err = kernel.Text(fsys, HostPressure)
	}
	if err != nil || !present {
		return measurement.Unobserved[uint64](resourceadmission.ReasonPressureUnavailable)
	}
	total, err := cgroup.ParsePSISomeTotal(text)
	if err != nil {
		return measurement.Unobserved[uint64](resourceadmission.ReasonMalformed)
	}
	return measurement.Observed(total)
}

func isRealRoot(fsys fs.FS, where cgrouppath.Location) bool {
	if where.Hidden || where.Dir != where.Top {
		return false
	}
	_, nonRoot, err := kernel.Text(fsys, path.Join(where.Dir, nonRootMarker))
	return err == nil && !nonRoot
}
