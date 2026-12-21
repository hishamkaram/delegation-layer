package waitinventory

import (
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

// historicalDaemonWaitPendingError preserves the existing pending cause while
// identifying the one positively observed historical-custodian origin. It lends
// no Wait handle or closure knowledge to the bool settlement port.
type historicalDaemonWaitPendingError struct{ cause error }

func (e *historicalDaemonWaitPendingError) Error() string              { return e.cause.Error() }
func (e *historicalDaemonWaitPendingError) Unwrap() error              { return e.cause }
func (*historicalDaemonWaitPendingError) HistoricalDaemonWaitPending() {}

func newHistoricalDaemonWaitPending() error {
	return &historicalDaemonWaitPendingError{cause: infraprotocol.ErrOwnerPending}
}

// Pending treats every live historical resident as a possible
// holder of the daemon's sole Wait: closure is unknown until it exits.
func Pending(startupsettlement.Evidence, startupsettlement.Record, string) error {
	return newHistoricalDaemonWaitPending()
}
