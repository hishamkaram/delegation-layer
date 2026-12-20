//go:build linux

package cgroupfs

import (
	"os"
	"strconv"
)

func Current() (Location, error) { return observe(SelfCgroupPath) }

func ProcessPath(pid int) (string, error) {
	location, err := observe("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return "", err
	}
	return location.CurrentPath(), nil
}

func observe(cgroupPath string) (Location, error) {
	cgroupData, err := os.ReadFile(cgroupPath)
	if err != nil {
		return Location{}, err
	}
	mountData, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return Location{}, err
	}
	return Resolve(cgroupData, mountData)
}
