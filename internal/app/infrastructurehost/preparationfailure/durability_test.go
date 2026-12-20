package preparationfailure_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A preparation that stopped on a failed durability proof reaches the caller
// as uncertain durability after the owner RPC, never as a migration
// requirement: a retry repeats the proof. An opaque barrier cause joined to it
// stays an independent owner fault beside it.
func TestUncertainDurabilityPreparationSurvivesTheOwnerWire(t *testing.T) {
	barrier := errors.New("/private/fixture/directory barrier failed")
	for name, fixture := range map[string]struct {
		err         error
		independent bool
	}{
		"bare":                 {prooferr.ErrUncertainDurability, false},
		"with barrier cause":   {errors.Join(prooferr.ErrUncertainDurability, barrier), true},
		"recovery transported": {&recoveryfault.PrivateRecoveryError{ReasonCode: "transition_pending", Err: prooferr.ErrUncertainDurability}, false},
	} {
		t.Run(name, func(t *testing.T) {
			failure := (infrastructurehost.Host{}).ClassifyPreparation(fixture.err)
			if failure.Causes != infrapreparation.PreparationCauseUncertainDurability || failure.IndependentFault != fixture.independent {
				t.Fatalf("uncertain durability classification = %+v", failure)
			}
			data, err := controlrecord.MarshalCanonical(failure)
			if err != nil {
				t.Fatal(err)
			}
			var decoded infrapreparation.PreparationFailure
			if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != failure {
				t.Fatalf("uncertain durability across the strict wire: %+v: %v", decoded, err)
			}
			projected := preparationfailure.OutcomeError(infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: decoded})
			if !errors.Is(projected, prooferr.ErrUncertainDurability) ||
				errors.Is(projected, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.Is(projected, grouprecord.ErrGroupMigrationRequired) ||
				errors.Is(projected, pueue.ErrPrivateSupervisorMigrationBusy) || errors.Is(projected, grouprecord.ErrGroupMigrationBusy) ||
				errors.Is(projected, infraprotocol.ErrOwnerRequest) != fixture.independent {
				t.Fatalf("uncertain durability projected as %v", projected)
			}
		})
	}
}

// An OK outcome that still reports a failure is an identity contradiction,
// unless the reported failure is a failed durability proof: then the proof
// failure keeps its own class and no identity verdict is attached beside it.
func TestOKOutcomeWithUncertainFailureDecidesNoIdentity(t *testing.T) {
	for name, fixture := range map[string]struct {
		err      error
		identity bool
	}{
		"uncertain durability": {prooferr.ErrUncertainDurability, false},
		"evidence fault":       {task.ErrEvidenceFault, true},
	} {
		t.Run(name, func(t *testing.T) {
			outcome := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationOK, Failure: (infrastructurehost.Host{}).ClassifyPreparation(fixture.err)}
			if err := outcome.Validate(); err != nil {
				t.Fatalf("fixture outcome is not valid: %v", err)
			}
			projected := preparationfailure.OutcomeError(outcome)
			if errors.Is(projected, infraorigin.ErrIdentity) != fixture.identity || !errors.Is(projected, fixture.err) {
				t.Fatalf("OK outcome with %v projected as %v; want identity=%t", fixture.err, projected, fixture.identity)
			}
		})
	}
}
