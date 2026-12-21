package launch

// Causes remain available for classification, but decoder/domain diagnostics
// may quote payload bytes or keys and therefore never render through Error.
type redactedContextReadError struct{ cause error }

func (redactedContextReadError) Error() string {
	return "infrastructure launch context unavailable or invalid"
}
func (e redactedContextReadError) Unwrap() error { return e.cause }

func RedactRead(cause error) error { return redactedContextReadError{cause: cause} }
