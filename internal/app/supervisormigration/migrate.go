package supervisormigration

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Clients binds each acquired transition client to its daemon lifetime.
// Hold returns the release operation for this client, including pending work.
// BeforeReadiness runs after the committed report and before admission probes.
type Clients interface {
	Hold(*pueue.Client, error) func(error) error
	BeforeReadiness(*pueue.Client, error)
}

// Migration owns a manual transition. Without an external daemon lifetime
// the host closes both clients as part of this transition.
type Migration struct{ Clients Clients }

func (m Migration) hold(client *pueue.Client, cause error) func(error) error {
	if m.Clients != nil {
		return m.Clients.Hold(client, cause)
	}
	return func(err error) error { return supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err) }
}

func (m Migration) MigrateOwn(ctx context.Context, store *taskdir.Store, lookup installation.ExecutableLookup, options pueue.Options, observation *infraobservation.PreparationObservation) (infrapreparation.ManualMigrationReport, error) {
	state, migrationErr := inspectSupervisorMigration(ctx, store.Root, lookup, options, store)
	release := m.hold(state.current, migrationErr)
	result, _, resultErr := manualSupervisorMigrationResult(state, migrationErr)
	report, reportErr := Report(result)
	if m.Clients != nil {
		m.Clients.BeforeReadiness(state.current, resultErr)
	}
	// The committed migration report survives an operational readiness fault.
	// Preparation owns its own transition after migration released bootstrap.
	var prepared *pueue.Client
	var preparationErr error
	if resultErr == nil && state.current != nil {
		prepared, preparationErr = supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(ctx, lookup, store, options)
	}
	releasePreparation := m.hold(prepared, preparationErr)
	preparationErr = releasePreparation(preparationErr)
	if resultErr == nil && reportErr == nil && preparationErr == nil && state.current != nil {
		observation.RecordReady()
	}
	transitionErr := release(resultErr)
	return report, errors.Join(transitionErr, reportErr, preparationErr)
}
