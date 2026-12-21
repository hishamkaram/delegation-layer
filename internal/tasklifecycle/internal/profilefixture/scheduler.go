package profilefixture

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
)

type schedulerDispatchCandidates struct {
	preparation *arrivalfixture.Gate
	executable  string
}

func (source schedulerDispatchCandidates) Current(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if err := source.preparation.Wait(); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	profile := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: source.executable, Directory: request.CanonicalCwd,
			Environment: slices.Clone(environment), Predicate: predicateref.FixturePredicateRef(),
		},
		ObservedVersion: "scheduler-dispatch-fixture",
		Effective: effectivepolicy.EffectiveConfig{
			Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte(request.RequestedConfig.Model)),
		},
	}
	return providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return profile, nil
	})(request, environment)
}

func (source schedulerDispatchCandidates) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	return providercandidate.ProfileCandidate{}, false, errors.New("fresh dispatch unexpectedly requested a historical candidate")
}

func Scheduler(preparation *arrivalfixture.Gate, executable string) schedulerDispatchCandidates {
	return schedulerDispatchCandidates{preparation: preparation, executable: executable}
}
