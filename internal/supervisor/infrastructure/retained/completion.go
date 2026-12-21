package retained

// ResidentCleanupCompletion is the fixed host's cleanup-attempt observation.
// The producer owns the completion signal and retained resource graph. Done
// means all borrowers settled and cleanup was attempted; it does not establish
// successful release. This port grants no native operation or closure authority.
type ResidentCleanupCompletion interface {
	error
	RetainsResidentCleanup()
	CleanupDone() <-chan struct{}
	CleanupErr() error
	CleanupPending() bool
}
