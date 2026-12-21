package commandinput

// ScopedModelArguments select one approved path for advisory discovery. The
// binding is derived by Native before any inspection or supervisor is created.
type ScopedModelArguments struct {
	ExpectedRoot  string
	WorkspaceFile string
	RelativePath  string
}

func (a ScopedModelArguments) Requested() bool {
	return a.ExpectedRoot != "" || a.WorkspaceFile != "" || a.RelativePath != ""
}
