package app

import (
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/turnbaseline"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func runTurnBaseline(store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, profile providerprofile.PreparedProfile, child *workerchild.Child, inputs turnbaseline.Options) commandcapture.Result {
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     inputs.Environment,
		PrepareProfile:  func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) { return profile, nil },
		ExecutionHooks:  inputs.ExecutionHooks,
	}
	result := runProvider(controlresponse.New("dispatch"), store, td, req, profile, nil, child, deps)
	return commandcapture.Result{Response: result.response, Code: result.code, Err: result.err}
}

func TestNativeBaselineGuardianRefusesIndependentLineageQuery(t *testing.T) {
	turnbaseline.NativeBaselineGuardianRefusesIndependentLineageQuery(t, runTurnBaseline)
}

func TestManagedTurnBaselineExpiredRunnerRefusesProvider(t *testing.T) {
	turnbaseline.ManagedTurnBaselineExpiredRunnerRefusesProvider(t, runTurnBaseline)
}

func TestManagedTurnBaselineScratchInsideCheckoutRefusesProvider(t *testing.T) {
	turnbaseline.ManagedTurnBaselineScratchInsideCheckoutRefusesProvider(t, runTurnBaseline)
}

func TestManagedTurnBaselineDeadlineDuringGitStopsAndJoins(t *testing.T) {
	turnbaseline.ManagedTurnBaselineDeadlineDuringGitStopsAndJoins(t, runTurnBaseline)
}

func TestManagedTurnBaselineFailureRefusesProviderLaunch(t *testing.T) {
	turnbaseline.ManagedTurnBaselineFailureRefusesProviderLaunch(t, runTurnBaseline)
}

func TestManagedTurnBaselinePrecedesProviderStart(t *testing.T) {
	turnbaseline.ManagedTurnBaselinePrecedesProviderStart(t, runTurnBaseline)
}
