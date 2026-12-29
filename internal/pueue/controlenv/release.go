//go:build !race

package controlenv

func buildEnvironmentKey(string) bool { return false }
