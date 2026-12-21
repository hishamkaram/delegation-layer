package retirementfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/retention"
)

// Guard supplies external facts. The zero value reports every
// external fact as positively clear.
type Guard struct {
	Facts *retention.ExternalFacts
}

func Clear() retention.ExternalFacts {
	return retention.ExternalFacts{
		QueueRow:              retention.ObservationAbsent,
		CustodyReleasePending: retention.ObservationAbsent,
		Schedule:              retention.ScheduleNone,
		WorkspaceRegistration: retention.ObservationAbsent,
	}
}

func (g Guard) TaskRetirementFactsContext(context.Context, string) (retention.ExternalFacts, error) {
	if g.Facts != nil {
		return *g.Facts, nil
	}
	return Clear(), nil
}
