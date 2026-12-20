//go:build unix

package envsnapshot

// TemporaryRoot is the parent a launch with this environment allocates its
// scratch directories under: the selected TMPDIR, else the native default.
// It never reads the process environment.
func TemporaryRoot(environment []string) string {
	// The fallback is os.TempDir's native Linux/macOS default.
	if root := Value(environment, "TMPDIR"); root != "" {
		return root
	}
	return "/tmp"
}
