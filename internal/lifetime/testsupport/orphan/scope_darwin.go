package orphan

const DarwinMode = "DELEGATE_DARWIN_NESTED_HELPER"

// DarwinSession leaves a marked child in its own session for the live
// process-scope owner to observe and terminate after parent exit.
func DarwinSession() (int, error) {
	return start([]string{"-test.run=^TestDarwinProcessScopeCleansReparentedSession$"}, []string{DarwinMode + "=orphan-child"}, nil, nil)
}
