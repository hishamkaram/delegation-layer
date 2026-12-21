package waitmarker

// The consumer-owned marker double tests projection only. Infrastructure tests
// separately prove that production emits it solely for a validated live owner.
type HistoricalError struct{ Cause error }

func (e *HistoricalError) Error() string              { return "historical Wait fixture pending" }
func (e *HistoricalError) Unwrap() error              { return e.Cause }
func (*HistoricalError) HistoricalDaemonWaitPending() {}
