//go:build linux

package cgroupread

import (
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgrouppath"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/groupmemstat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/psistat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotastat"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

// Reader reads cgroup v2 state through one file tree rooted at the
// filesystem root: /proc for placement and mounts, and the cgroup2 mount
// wherever mountinfo says it is. It is stateless.
type Reader struct {
	fsys fs.FS
}

func New(fsys fs.FS) Reader { return Reader{fsys: fsys} }

// maxObservedAncestors bounds the cgroup levels read per sample. Deeper
// hierarchies are reported as incomplete coverage, never as complete.
const maxObservedAncestors = 128

// Membership resolves the current cgroup identity of target, empty and
// unavailable whenever Sample could not place it.
func (g Reader) Membership(target resourceadmission.Target) measurement.Reading[string] {
	where, reason := cgrouppath.Resolve(g.fsys, target)
	if reason != "" {
		return measurement.Unobserved[string](reason)
	}
	return measurement.Observed(where.Path)
}

// Sample reads the target cgroup, its memory PSI and every visible level up
// to the mount root.
func (g Reader) Sample(target *resourceadmission.Target) measurement.Reading[measurement.CgroupSample] {
	if target == nil {
		return measurement.Unobserved[measurement.CgroupSample](resourceadmission.ReasonTargetUnavailable)
	}
	where, reason := cgrouppath.Resolve(g.fsys, *target)
	if reason != "" {
		return measurement.Unobserved[measurement.CgroupSample](reason)
	}
	dirs, complete := cgroup.Chain(where.Dir, where.Top, maxObservedAncestors)
	levels := make([]measurement.CgroupLevel, len(dirs))
	for i, levelDir := range dirs {
		levels[i] = measurement.CgroupLevel{Path: levelDir, Memory: groupmemstat.Read(g.fsys, levelDir), CPU: quotastat.Read(g.fsys, levelDir)}
		if where.MemoryOutside {
			levels[i].Memory = measurement.Unobserved[measurement.LevelMemory](resourceadmission.ReasonCgroupUnsupported)
		}
		if where.CPUOutside {
			levels[i].CPU = measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonCgroupUnsupported)
		}
	}
	return measurement.Observed(measurement.CgroupSample{Path: where.Path, PSIStallUS: psistat.Read(g.fsys, where), Levels: levels, HiddenAncestors: where.Hidden || !complete})
}
