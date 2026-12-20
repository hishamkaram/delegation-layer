package continuation

import (
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// currentOutputReference maps an exact v4, v5, v6, or projection v7
// reference to the current reference that shares its route-preserving or
// modeled launch shape.
func CurrentOutputReference(mode string, source predicateref.PredicateRef) (predicateref.PredicateRef, bool) {
	switch {
	case ccrcontract.IsProjectionReference(mode, source), source.Equal(ccrcontract.AdvisoryReference(mode, true)), source.Equal(ccrcontract.PreAttributionReference(mode, true)), source.Equal(ccrcontract.ScopedReference(mode, true)):
		return ccrcontract.Reference(mode), true
	case source.Equal(ccrcontract.AdvisoryReference(mode, false)), source.Equal(ccrcontract.PreAttributionReference(mode, false)), source.Equal(ccrcontract.ScopedReference(mode, false)):
		return ccrcontract.ModeledReference(mode), true
	default:
		return predicateref.PredicateRef{}, false
	}
}
