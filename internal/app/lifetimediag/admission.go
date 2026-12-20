package lifetimediag

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"
)

// StageCleanupReporter sends an admission write attempt's stage
// cleanup failure to the invocation's diagnostic channel. The submission
// stands, so the cause never changes the dispatch result; like the guardian's
// stage cleanup line it names only cause identities, never error text.
func StageCleanupReporter(report func(error)) func(error) {
	return func(cause error) {
		observationdiag.Report(report, errors.New(Line("admission stage cleanup", cause)))
	}
}
