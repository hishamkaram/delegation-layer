package continuation

import (
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// SuccessorReference selects the reference that judges a successor. A turn that
// is interactive, or follows an interactive one, takes the current contract of
// its own mode of use; the recorded launch shape always stays. An unknown
// source is returned unchanged, so preparation refuses it.
func SuccessorReference(request taskspec.TaskRecord, source predicateref.PredicateRef) predicateref.PredicateRef {
	interactive := request.RequestedConfig.Interactive
	if interactive || ccrcontract.IsInteractionReference(request.Mode, source) {
		recorded, err := ccrcontract.PreparationForReference(source, request.Mode)
		if err != nil {
			return source
		}
		return ccrcontract.CurrentReference(request.Mode, interactive, recorded.Launch)
	}
	if target, ok := CurrentOutputReference(request.Mode, source); ok {
		return target
	}
	return source
}

// CurrentOutputReference maps an exact v4, v5, v6, or projection v7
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
