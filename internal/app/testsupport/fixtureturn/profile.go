package fixtureturn

import (
	"path/filepath"

	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ExecutionProfile(req *taskspec.TaskRecord, executable string, arguments []string) providerprofile.PreparedProfile {
	canonical, err := filepath.EvalSymlinks(executable)
	if err == nil {
		executable = canonical
	}
	return providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: executable, Arguments: arguments, Directory: req.CanonicalCwd, Predicate: predicateref.FixturePredicateRef()},
		ObservedVersion: "fixture-v2",
		Effective:       effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("app-test"))},
	}
}
