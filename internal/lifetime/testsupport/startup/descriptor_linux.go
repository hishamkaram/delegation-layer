//go:build linux

package startup

func independentFixtureFDDirectory() string { return "/proc/self/fd" }
