//go:build linux

package groupmemstat

import (
	"io/fs"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

// optionalLimit reads a memory limit file; an absent file means no limit.
func optionalLimit(fsys fs.FS, dir, name string) (measurement.Limit, error) {
	text, present, err := kernel.Text(fsys, path.Join(dir, name))
	if err != nil || !present {
		return measurement.Limit{}, err
	}
	parsed, parseErr := cgroup.ParseLimit(text)
	return measurement.Limit{Bytes: parsed.Bytes, Set: parsed.Set}, parseErr
}

// Read reads the limits of one level and, only when a limit is set,
// the working-set estimate memory.current minus inactive_file.
func Read(fsys fs.FS, dir string) measurement.Reading[measurement.LevelMemory] {
	maxLimit, err := optionalLimit(fsys, dir, "memory.max")
	if err != nil {
		return measurement.Unobserved[measurement.LevelMemory](kernel.Reason(err))
	}
	highLimit, err := optionalLimit(fsys, dir, "memory.high")
	if err != nil {
		return measurement.Unobserved[measurement.LevelMemory](kernel.Reason(err))
	}
	if !maxLimit.Set && !highLimit.Set {
		return measurement.Observed(measurement.LevelMemory{})
	}
	current, err := kernel.Uint(fsys, dir, "memory.current")
	if err != nil {
		return measurement.Unobserved[measurement.LevelMemory](kernel.Reason(err))
	}
	inactive, err := kernel.Keyed(fsys, dir, "memory.stat", "inactive_file")
	if err != nil {
		return measurement.Unobserved[measurement.LevelMemory](kernel.Reason(err))
	}
	return measurement.Observed(measurement.LevelMemory{Max: maxLimit, High: highLimit, WorkingSet: WorkingSet(current, inactive)})
}

// WorkingSet is the estimate memory.current - inactive_file, saturating at
// zero. It is an estimate only: inactive file pages are not guaranteed
// reclaimable.
func WorkingSet(current, inactiveFile uint64) uint64 {
	if inactiveFile >= current {
		return 0
	}
	return current - inactiveFile
}
