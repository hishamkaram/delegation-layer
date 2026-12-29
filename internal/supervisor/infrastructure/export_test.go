package infrastructure

import (
	"context"
	"sync/atomic"
	"testing"

	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// RuntimeRestartWireForTest connects an external application classifier to the
// existing real-store/Unix server fixture. It exists only in the test image;
// production authority and launch APIs are unchanged.
func RuntimeRestartWireForTest(t *testing.T, cause error, classify func(error) infrapreparation.PreparationFailure) (infrapreparation.PreparationOutcome, error) {
	t.Helper()
	return runtimeRestartWireForTest(t, cause, classify, true)
}

// RuntimeRestartRefusalWireForTest models a host failure before any restart
// was accepted: the host returns no report, as a custody refusal does.
func RuntimeRestartRefusalWireForTest(t *testing.T, cause error, classify func(error) infrapreparation.PreparationFailure) (infrapreparation.PreparationOutcome, error) {
	t.Helper()
	return runtimeRestartWireForTest(t, cause, classify, false)
}

func runtimeRestartWireForTest(t *testing.T, cause error, classify func(error) infrapreparation.PreparationFailure, accepted bool) (infrapreparation.PreparationOutcome, error) {
	t.Helper()
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		classify: classify,
		restart: func(_ context.Context, operation Operation, _ infralaunch.LaunchContext, from infrastartup.StartupReference, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
			if !accepted {
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, cause
			}
			current, err := infrastartup.ReferenceStartup(operation.Intent())
			if err != nil {
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
			}
			return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartSuccessorAccepted, Successor: current}, cause
		},
	}, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
	// The injected retained marker has no resource of its own. Preserve its
	// expected server fault while still closing the fixture's actual borrowers.
	f.expectedCleanupFault = cause
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	return infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{
		Operation: f.entry.operation.Intent().Inputs.Initial,
		Context:   f.entry.operation.defaultContextReference(),
	})
}

// RuntimeRestartCommitGuardDeadlineForTest runs an accepted runtime restart
// whose host reaches the resident's real generation-commit guard and lets the
// deadline land inside that guard's startup-intent read. It reports the actual
// wire outcome and whether the server still admits same-From reconciliation.
func RuntimeRestartCommitGuardDeadlineForTest(t *testing.T, classify func(error) infrapreparation.PreparationFailure) (infrapreparation.PreparationOutcome, bool, error) {
	t.Helper()
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		classify: classify,
		restart: func(ctx context.Context, operation Operation, _ infralaunch.LaunchContext, from infrastartup.StartupReference, guards ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
			current, err := infrastartup.ReferenceStartup(operation.Intent())
			if err != nil {
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
			}
			root := operation.Intent().Inputs.Root
			if err = guards.GuardPrivateGenerationCommit(ctx, root, func() error { return nil }); err != nil {
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
			}
			fired := new(atomic.Bool)
			err = guards.GuardPrivateGenerationCommit(withFrameDeadline(ctx, fired, 1, ".LatestPinnedIntent", ".ReadPinnedIntent"), root, func() error { return nil })
			if !fired.Load() {
				t.Error("deadline never reached the commit guard's intent read")
			}
			return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartSuccessorAccepted, Successor: current}, err
		},
	}, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{
		Operation: f.entry.operation.Intent().Inputs.Initial,
		Context:   f.entry.operation.defaultContextReference(),
	})
	return outcome, f.server.keepsRuntimeReconciliation() && !f.server.isClosing(), err
}
