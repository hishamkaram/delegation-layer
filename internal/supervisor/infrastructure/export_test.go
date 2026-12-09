package infrastructure

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// RuntimeRestartWireForTest connects an external application classifier to the
// existing real-store/Unix server fixture. It exists only in the test image;
// production authority and launch APIs are unchanged.
func RuntimeRestartWireForTest(t *testing.T, cause error, classify func(error) PreparationFailure) (PreparationOutcome, error) {
	t.Helper()
	return runtimeRestartWireForTest(t, cause, classify, true)
}

// RuntimeRestartRefusalWireForTest models a host failure before any restart
// was accepted: the host returns no report, as a custody refusal does.
func RuntimeRestartRefusalWireForTest(t *testing.T, cause error, classify func(error) PreparationFailure) (PreparationOutcome, error) {
	t.Helper()
	return runtimeRestartWireForTest(t, cause, classify, false)
}

func runtimeRestartWireForTest(t *testing.T, cause error, classify func(error) PreparationFailure, accepted bool) (PreparationOutcome, error) {
	t.Helper()
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		classify: classify,
		restart: func(_ context.Context, operation Operation, _ LaunchContext, from StartupReference, _ ResidentGuards, _ DaemonWaitOwner) (Disposition, RuntimeRestartReport, error) {
			if !accepted {
				return Disposition{}, RuntimeRestartReport{}, cause
			}
			current, err := ReferenceStartup(operation.Intent())
			if err != nil {
				return Disposition{}, RuntimeRestartReport{}, err
			}
			return Disposition{}, RuntimeRestartReport{From: from, Phase: RuntimeRestartSuccessorAccepted, Successor: current}, cause
		},
	}, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
	// The injected retained marker has no resource of its own. Preserve its
	// expected server fault while still closing the fixture's actual borrowers.
	f.expectedCleanupFault = cause
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	owner, err := ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	return RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, PreparationRequest{
		Operation: f.entry.operation.Intent().Inputs.Initial,
		Context:   f.entry.operation.defaultContextReference(),
	})
}

// RuntimeRestartCommitGuardDeadlineForTest runs an accepted runtime restart
// whose host reaches the resident's real generation-commit guard and lets the
// deadline land inside that guard's startup-intent read. It reports the actual
// wire outcome and whether the server still admits same-From reconciliation.
func RuntimeRestartCommitGuardDeadlineForTest(t *testing.T, classify func(error) PreparationFailure) (PreparationOutcome, bool, error) {
	t.Helper()
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		classify: classify,
		restart: func(ctx context.Context, operation Operation, _ LaunchContext, from StartupReference, guards ResidentGuards, _ DaemonWaitOwner) (Disposition, RuntimeRestartReport, error) {
			current, err := ReferenceStartup(operation.Intent())
			if err != nil {
				return Disposition{}, RuntimeRestartReport{}, err
			}
			root := operation.Intent().Inputs.Root
			if err = guards.GuardPrivateGenerationCommit(ctx, root, func() error { return nil }); err != nil {
				return Disposition{}, RuntimeRestartReport{}, err
			}
			fired := new(atomic.Bool)
			err = guards.GuardPrivateGenerationCommit(withFrameDeadline(ctx, fired, 1, ".latestPinnedIntent", ".readPinnedIntent"), root, func() error { return nil })
			if !fired.Load() {
				t.Error("deadline never reached the commit guard's intent read")
			}
			return Disposition{}, RuntimeRestartReport{From: from, Phase: RuntimeRestartSuccessorAccepted, Successor: current}, err
		},
	}, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	owner, err := ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, PreparationRequest{
		Operation: f.entry.operation.Intent().Inputs.Initial,
		Context:   f.entry.operation.defaultContextReference(),
	})
	return outcome, f.server.keepsRuntimeReconciliation() && !f.server.isClosing(), err
}
