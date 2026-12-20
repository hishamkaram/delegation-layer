package restartstate

import (
	"errors"
)

// HistoricalWaitPendingOnly accepts only graphs in which every independent
// branch carries the owner's historical pending tag: an untagged identity,
// evidence or cancellation fault keeps its own outcome.
func HistoricalWaitPendingOnly(err error) bool {
	if err == nil {
		return false
	}
	if _, tagged := err.(interface{ HistoricalDaemonWaitPending() }); tagged {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !HistoricalWaitPendingOnly(child) {
				return false
			}
		}
		return true
	}
	return HistoricalWaitPendingOnly(errors.Unwrap(err))
}
