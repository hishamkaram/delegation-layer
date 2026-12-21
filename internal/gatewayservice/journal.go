package gatewayservice

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/invocation"

	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/deadline"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

// ObserveGUIUpgradeInvocation borrows the existing profile lock and reads the
// validated immutable active request. It never evaluates recovery eligibility,
// reads child progress, calls launchd or changes a journal or source selection.
func (m *Manager) ObserveGUIUpgradeInvocation(ctx context.Context, requested guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error) {
	return m.observeGUIUpgradeFacts(ctx, requested, false)
}

// ObserveGUIUpgradeProgress adds validated dated record facts, never liveness,
// closure, eligibility or an attribution of an earlier refusal.
func (m *Manager) ObserveGUIUpgradeProgress(ctx context.Context, requested guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error) {
	return m.observeGUIUpgradeFacts(ctx, requested, true)
}

func (m *Manager) observeGUIUpgradeFacts(ctx context.Context, requested guiobservation.GUIUpgradeInvocationComparison, withProgress bool) (guiobservation.GUIUpgradeInvocationObservation, error) {
	observation := guiobservation.GUIUpgradeInvocationObservation{State: "unobserved", ObservedAt: time.Now().UTC()}
	if err := deadline.Require(ctx); err != nil {
		return observation, err
	}
	if requested.Profile != m.config.ProfileDirectory {
		return observation, servicedef.ErrConfiguration
	}
	if err := guiobservation.Validate(requested); err != nil {
		return observation, err
	}
	if m.config.Platform != servicedef.MacOS {
		observation.State = "not_applicable"
		return observation, nil
	}
	err := m.WithProfileLock(ctx, func() error {
		view := invocation.Inspect(m.config.ProfileDirectory)
		previous, found, err := view.Active()
		if err != nil {
			return err
		}
		observation.ObservedAt = time.Now().UTC()
		observation.State = "absent"
		if found {
			observation.State = "observed"
			observation.Retained = guiobservation.Retained(requested, previous)
		}
		if found && withProgress {
			observation.Progress, err = readGUIUpgradeProgress(view, previous)
			if err != nil {
				return err
			}
		}
		observation.ObservedAt = time.Now().UTC()
		return ctx.Err()
	})
	if err != nil {
		observation.State, observation.Retained, observation.Progress = "unobserved", nil, nil
	}
	return observation, err
}

func readGUIUpgradeProgress(view invocation.Reader, request guiupgrade.Request) (*guiobservation.GUIUpgradeProgressFacts, error) {
	outcome, err := view.Committed(request)
	if err != nil {
		return nil, err
	}
	facts := &guiobservation.GUIUpgradeProgressFacts{RequestDeadline: request.Deadline, ExpectedOperation: request.ExpectedOperation, NoNewNativeOperation: request.NoNewNativeOperation, ResultPresent: outcome.HasResult, NotStartedPresent: outcome.HasProof}
	for _, marker := range []struct {
		name  string
		value *bool
	}{{"attempted", &facts.Attempted}, {"claim", &facts.Claimed}, {"joined", &facts.Joined}, {"cleaned", &facts.Cleaned}} {
		*marker.value, err = view.Marker(request, marker.name)
		if err != nil {
			return nil, err
		}
	}
	if outcome.HasProof {
		code := outcome.Proof.ExitCode
		facts.NotStartedExitCode = &code
	}
	if outcome.HasResult {
		facts.Result, err = guiobservation.Synopsis(outcome.Result)
		if err != nil {
			return nil, err
		}
	}
	return facts, nil
}
