package role

// BundleRole is a metadata observation of one role in the selected installation.
// Err describes observation or validation failure; no executable is launched.
type BundleRole struct {
	Path string
	Err  error
}

func ObserveBindingRole(path, name string) BundleRole {
	if path == "" {
		return BundleRole{}
	}
	resolved, err := ResolveSupervisorExecutable(path, name)
	if err != nil {
		return BundleRole{Path: path, Err: err}
	}
	return BundleRole{Path: resolved}
}
