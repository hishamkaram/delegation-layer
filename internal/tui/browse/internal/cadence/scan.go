package cadence

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

// AfterScan spaces discovery passes by their measured cost while preserving the minimum interval.
func AfterScan(finished time.Time, elapsed time.Duration) time.Time {
	return finished.Add(max(history.DefaultScanInterval, 20*elapsed))
}
