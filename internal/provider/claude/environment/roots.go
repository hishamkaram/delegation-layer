package environment

// NativeEnvironment returns nonsecret Claude discovery locations and runtime
// roots. The foreground CCR launcher uses the same Claude configuration paths.
func NativeEnvironment(values []string) ([]string, []string, error) {
	environment, err := PrepareNative(values)
	if err != nil {
		return nil, nil, err
	}
	return environment.Values, environment.WritableRoots, nil
}
