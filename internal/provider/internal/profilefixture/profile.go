package profilefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Plan(request taskspec.TaskRecord) execution.Plan {
	return execution.Plan{Executable: "/bin/provider", Directory: request.CanonicalCwd, Predicate: predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(request.Provider + "/" + request.Mode))}}
}

func Profile(plan execution.Plan) providerprofile.PreparedProfile {
	return providerprofile.PreparedProfile{Plan: plan, ObservedVersion: "test-1", Effective: effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "test", Digest: taskdigest.ComputeSHA256([]byte("test-config"))}}
}
