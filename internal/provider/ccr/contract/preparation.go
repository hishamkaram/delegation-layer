package contract

import (
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func PreparationForReference(reference predicateref.PredicateRef, mode string) (Preparation, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return Preparation{}, err
	}
	switch {
	case reference.Equal(InteractionReference(mode, true)), reference.Equal(Reference(mode)), IsProjectionReference(mode, reference), reference.Equal(AdvisoryReference(mode, true)), reference.Equal(ScopedReference(mode, true)),
		reference.Equal(PreAttributionReference(mode, true)), reference.Equal(PreCredentialReference(mode, true)):
		return Preparation{Launch: ResumeRoutePreparation, Inspection: RouteInspection}, nil
	case reference.Equal(InteractionReference(mode, false)), reference.Equal(ModeledReference(mode)), reference.Equal(AdvisoryReference(mode, false)), reference.Equal(ScopedReference(mode, false)), reference.Equal(PreAttributionReference(mode, false)),
		reference.Equal(PreCredentialReference(mode, false)):
		return Preparation{Launch: LegacyPreparation, Inspection: RouteInspection}, nil
	case reference.Equal(PreviousReference(mode)), reference.Equal(HistoricalReference(mode)):
		return Preparation{Launch: LegacyPreparation, Inspection: LegacyInspection}, nil
	default:
		return Preparation{}, taskfault.ErrIdentityMismatch
	}
}
