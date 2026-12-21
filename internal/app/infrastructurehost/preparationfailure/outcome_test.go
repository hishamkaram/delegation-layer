package preparationfailure

import (
	"context"
	"errors"
	"testing"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestInfrastructurePreparationOutcomeKeepsConditionSeparate(t *testing.T) {
	for _, fixture := range []struct {
		condition infradisposition.PreparationCondition
		want      error
	}{
		{infradisposition.PreparationOK, nil},
		{infradisposition.PreparationPending, infraprotocol.ErrOwnerPending},
		{infradisposition.PreparationBusy, infraprotocol.ErrOwnerBusy},
		{infradisposition.PreparationIncompatible, infraprotocol.ErrOwnerIncompatible},
		{infradisposition.PreparationRefused, infraprotocol.ErrOwnerRequest},
		{infradisposition.PreparationFault, infraprotocol.ErrOwnerRequest},
		{infradisposition.PreparationTimeout, context.DeadlineExceeded},
	} {
		projected := OutcomeError(infrapreparation.PreparationOutcome{Condition: fixture.condition})
		if !errors.Is(projected, fixture.want) {
			t.Fatalf("condition %s: %v", fixture.condition, projected)
		}
	}
	if projected := OutcomeError(infrapreparation.PreparationOutcome{}); projected != nil {
		t.Fatalf("no verified reply invented a domain error: %v", projected)
	}
	busy := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationBusy, Failure: infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseLockBusy}}
	if projected := OutcomeError(busy); !errors.Is(projected, task.ErrLockBusy) || errors.Is(projected, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("known busy became independent fault: %v", projected)
	}
	invalid := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: infrapreparation.PreparationFailure{Causes: 1 << 31}}
	if projected := OutcomeError(invalid); !errors.Is(projected, infraorigin.ErrIdentity) {
		t.Fatalf("unknown causes were accepted: %v", projected)
	}
}
