package launch

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// isUpgradableOutputReference reports whether reference is one of the exact
// native run revisions that the newest run interpreter corrects.
func isUpgradableOutputReference(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(runcontract.HistoricalReferenceForMode(mode)) || reference.Equal(runcontract.HistoricalCurrentReferenceForMode(mode)) ||
		reference.Equal(runcontract.HistoricalCurrentV4ReferenceForMode(mode))
}
