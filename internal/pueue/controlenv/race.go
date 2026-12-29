//go:build race

package controlenv

// buildEnvironmentKey admits the caller's race-runtime options in race-built
// binaries only, so test children keep the diagnostics and exit delay their
// caller chose. It adds no default; release builds admit nothing here.
func buildEnvironmentKey(key string) bool { return key == "GORACE" }
