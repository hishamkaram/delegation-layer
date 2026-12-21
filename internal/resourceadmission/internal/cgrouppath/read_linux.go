//go:build linux

package cgrouppath

import (
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/cgroupfs"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
)

const (
	MountinfoFile  = "proc/self/mountinfo"
	SelfCgroupFile = "proc/self/cgroup"
)

// Location is a target cgroup placed on the filesystem.
type Location struct {
	// Path is the identity of the cgroup: its directory as resolved by the
	// canonical lifetime resolver, relative to the filesystem root.
	Path string
	// Dir and Top are the cgroup directory and the mount point directory,
	// relative to the filesystem root.
	Dir           string
	Top           string
	Hidden        bool
	MemoryOutside bool
	CPUOutside    bool
}

// Resolve resolves the target's cgroup and its mount with the canonical
// lifetime resolver. A PID takes precedence over an explicit CgroupPath.
// Controllers that live in a v1 hierarchy are reported, not read.
func Resolve(fsys fs.FS, target resourceadmission.Target) (Location, resourceadmission.Reason) {
	source := SelfCgroupFile
	if target.PID > 0 {
		source = path.Join("proc", strconv.Itoa(target.PID), "cgroup")
	}
	text, present, err := kernel.Text(fsys, source)
	switch {
	case err != nil:
		return Location{}, resourceadmission.ReasonUnreadable
	case !present:
		return Location{}, resourceadmission.ReasonScopeUnresolved
	}
	place, reason := parsePlacement(text)
	if reason != "" {
		return Location{}, reason
	}
	membership := []byte(text)
	if target.PID > 0 {
		if place.Deleted {
			return Location{}, resourceadmission.ReasonScopeUnresolved
		}
	} else {
		membership = []byte("0::" + target.CgroupPath + "\n")
	}
	mounts, present, err := kernel.Text(fsys, MountinfoFile)
	switch {
	case err != nil:
		return Location{}, resourceadmission.ReasonUnreadable
	case !present:
		return Location{}, resourceadmission.ReasonCgroupUnsupported
	}
	location, err := cgroupfs.Resolve(membership, []byte(mounts))
	if err != nil {
		return Location{}, resourceadmission.ReasonScopeUnresolved
	}
	return resolveDirectory(fsys, location, place)
}

func parsePlacement(data string) (cgroup.Placement, resourceadmission.Reason) {
	member, unified := cgroup.ParsePlacement(data)
	if !unified {
		return cgroup.Placement{}, resourceadmission.ReasonCgroupUnsupported
	}
	return member, ""
}

// resolveDirectory checks that the resolved directory exists on the filesystem.
func resolveDirectory(fsys fs.FS, location cgroupfs.Location, place cgroup.Placement) (Location, resourceadmission.Reason) {
	dir := strings.TrimPrefix(location.CurrentPath(), "/")
	top := strings.TrimPrefix(location.MountPath(), "/")
	if top == "" {
		top = "."
	}
	if dir == "" {
		dir = "."
	}
	if !fs.ValidPath(dir) || !fs.ValidPath(top) {
		return Location{}, resourceadmission.ReasonScopeUnresolved
	}
	if _, err := fs.Stat(fsys, dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Location{}, resourceadmission.ReasonScopeUnresolved
		}
		return Location{}, resourceadmission.ReasonUnreadable
	}
	return Location{
		Path: location.CurrentPath(), Dir: dir, Top: top, Hidden: location.MountRoot() != "/",
		MemoryOutside: place.MemoryOutside, CPUOutside: place.CPUOutside,
	}, ""
}
