package outcome

const (
	Malformed      = "invalid-output"
	Identity       = "identity-mismatch"
	Incomplete     = "incomplete-output"
	Empty          = "empty-output"
	OutputConflict = "output-conflict"
	ProviderFailed = "provider-failed"

	sealErrorPrefix = ProviderFailed + ": seal_error: "
)
