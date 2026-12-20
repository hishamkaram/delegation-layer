//go:build linux

package cgroupfs

import (
	"bufio"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const SelfCgroupPath = "/proc/self/cgroup"

type cgroupMount struct {
	root      string
	mountPath string
}

// Location is one immutable cgroup v2 membership resolved by the
// canonical lifetime resolver. It carries paths only; it grants no scope,
// process, or control authority.
type Location struct {
	mountRoot   string
	mountPath   string
	currentPath string
}

// MountRoot returns the cgroup v2 hierarchy path that the selected mount
// exposes at MountPath.
func (l Location) MountRoot() string { return l.mountRoot }

// MountPath returns the selected cgroup v2 mount point.
func (l Location) MountPath() string { return l.mountPath }

// CurrentPath returns the filesystem path of the membership inside MountPath.
func (l Location) CurrentPath() string { return l.currentPath }

// Resolve resolves raw /proc/<pid>/cgroup bytes against raw
// mountinfo bytes with the same rule lifetime uses for its own scopes. It
// performs no I/O. Both inputs must come from one observer's cgroup and mount
// namespace view, for example /proc/<pid>/cgroup and /proc/self/mountinfo read
// by the same process. A membership outside that view, which the kernel
// prints with leading ".." components, is an error, never a nearby path. Any
// failure returns the zero location.
func Resolve(cgroupData, mountInfoData []byte) (Location, error) {
	cgroupPath, err := Membership(cgroupData)
	if err != nil {
		return Location{}, err
	}
	mounts, err := parseMountInfo(mountInfoData)
	if err != nil {
		return Location{}, err
	}
	var selected Location
	bestRootLength := -1
	for _, mount := range mounts {
		relative, ok := relativeCgroupPath(mount.root, cgroupPath)
		if !ok || len(mount.root) <= bestRootLength {
			continue
		}
		current := filepath.Clean(filepath.Join(mount.mountPath, relative))
		if !Within(mount.mountPath, current) {
			continue
		}
		selected = Location{mountRoot: mount.root, mountPath: mount.mountPath, currentPath: current}
		bestRootLength = len(mount.root)
	}
	if bestRootLength < 0 {
		return Location{}, errors.New("no cgroup v2 mount contains the current cgroup")
	}
	return selected, nil
}

func Membership(data []byte) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	var path string
	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), ":", 3)
		if len(parts) != 3 || parts[0] != "0" || parts[1] != "" {
			continue
		}
		if path != "" {
			return "", errors.New("/proc cgroup has duplicate v2 entries")
		}
		if parts[2] == "" || !strings.HasPrefix(parts[2], "/") || strings.ContainsRune(parts[2], '\x00') {
			return "", errors.New("/proc cgroup v2 path is malformed")
		}
		// The kernel prints a membership outside the reader's cgroup namespace
		// with leading ".." components; cleaning would select a different
		// cgroup inside the view. Kernel paths are otherwise already clean.
		if parts[2] == "/.." || strings.HasPrefix(parts[2], "/../") {
			return "", errors.New("/proc cgroup v2 path is outside the cgroup namespace view")
		}
		if filepath.Clean(parts[2]) != parts[2] {
			return "", errors.New("/proc cgroup v2 path is malformed")
		}
		path = parts[2]
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("/proc cgroup has no v2 entry")
	}
	return path, nil
}

func parseMountInfo(data []byte) ([]cgroupMount, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 1024), 1<<20)
	var mounts []cgroupMount
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		separator := -1
		for index, field := range fields {
			if field == "-" {
				separator = index
				break
			}
		}
		if separator < 6 || separator+1 >= len(fields) || fields[separator+1] != "cgroup2" {
			continue
		}
		root, err := unescapeMountInfoPath(fields[3])
		if err != nil {
			return nil, err
		}
		mountPath, err := unescapeMountInfoPath(fields[4])
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(root) || !filepath.IsAbs(mountPath) {
			return nil, errors.New("mountinfo cgroup path is not absolute")
		}
		// A bind of a hierarchy outside the reader's cgroup namespace has a
		// root with leading ".." components. Cleaning it would claim the
		// visible root, so an unclean root is not a usable mount.
		if filepath.Clean(root) != root {
			continue
		}
		mounts = append(mounts, cgroupMount{root: root, mountPath: filepath.Clean(mountPath)})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(mounts) == 0 {
		return nil, errors.New("mountinfo has no cgroup v2 mount")
	}
	return mounts, nil
}

func unescapeMountInfoPath(value string) (string, error) {
	var builder strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] != '\\' {
			builder.WriteByte(value[index])
			continue
		}
		if index+3 >= len(value) {
			return "", errors.New("mountinfo path escape is truncated")
		}
		code := value[index+1 : index+4]
		var decoded byte
		switch code {
		case "040":
			decoded = ' '
		case "011":
			decoded = '\t'
		case "134":
			decoded = '\\'
		default:
			return "", fmt.Errorf("mountinfo path escape %q is unsupported", code)
		}
		builder.WriteByte(decoded)
		index += 3
	}
	return builder.String(), nil
}

func relativeCgroupPath(root, current string) (string, bool) {
	if root == "/" {
		return current, true
	}
	if current == root {
		return "/", true
	}
	prefix := root + "/"
	if strings.HasPrefix(current, prefix) {
		return strings.TrimPrefix(current, root), true
	}
	return "", false
}

func Within(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if base == "/" {
		return filepath.IsAbs(target)
	}
	return target == base || strings.HasPrefix(target, base+string(filepath.Separator))
}
