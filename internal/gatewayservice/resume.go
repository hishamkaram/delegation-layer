package gatewayservice

import (
	"context"

	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"

	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/deadline"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

// ResumeRetainedGUIUpgradeCurrent permits only an exact initial narrowing or
// continuation of a previously constrained request. It cannot broaden authority.
func (m *Manager) ResumeRetainedGUIUpgradeCurrent(ctx context.Context, input guiresume.GUIUpgradeResumeCurrentRequest) (guiupgrade.Result, error) {
	if err := deadline.Require(ctx); err != nil {
		return guiupgrade.Result{}, err
	}
	if err := input.Validate(m.config.Platform); err != nil {
		return guiupgrade.Result{}, err
	}
	return m.runGUIUpgrade(ctx, input.Profile, func() (guiupgrade.Request, bool, error) { return m.prepareRetainedGUIUpgradeCurrent(ctx, input) })
}

func (m *Manager) prepareRetainedGUIUpgradeCurrent(ctx context.Context, input guiresume.GUIUpgradeResumeCurrentRequest) (guiupgrade.Request, bool, error) {
	previous, found, err := m.slot.Active()
	if err != nil {
		return guiupgrade.Request{}, false, err
	}
	if !found {
		return guiupgrade.Request{}, false, guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeAbsent)
	}
	requested := guiupgrade.Request{Profile: input.Profile, Root: input.Root, ExpectedRoot: input.ExpectedRoot, SavedSource: input.SavedSource, Executable: previous.Executable, Accepted: input.Accepted}
	if previous.NoNewNativeOperation && previous.ExpectedOperation == "" {
		return m.reconcileGUIUpgrade(ctx, requested, previous)
	}
	return m.prepareInitialRetainedGUIUpgradeCurrent(ctx, requested, previous)
}

func (m *Manager) prepareInitialRetainedGUIUpgradeCurrent(ctx context.Context, requested, previous guiupgrade.Request) (guiupgrade.Request, bool, error) {
	if err := requested.CheckRetainedScope(previous); err != nil {
		return previous, false, err
	}
	if requested.SavedSource != previous.SavedSource {
		return previous, false, sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedSource, sourceconflict.ConflictSavedSourceChanged)
	}
	outcome, err := m.slot.Committed(previous)
	if err != nil {
		return previous, false, err
	}
	complete, err := m.slot.MarkersComplete(previous)
	if err != nil {
		return previous, false, err
	}
	requested, err = guiresume.Narrow(previous, requested, outcome.Result, outcome.HasResult, complete)
	if err != nil {
		return previous, false, err
	}
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}
