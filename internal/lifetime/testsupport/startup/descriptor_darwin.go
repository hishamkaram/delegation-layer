//go:build darwin

package startup

func independentFixtureFDDirectory() string { return "/dev/fd" }
