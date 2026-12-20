package legacy

import (
	"encoding/json"
	"slices"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clpolicy "github.com/hishamkaram/delegation-layer/internal/provider/claude/policy"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Portable(request taskspec.TaskRecord, predicateReference predicateref.PredicateRef, scope []string) (providercandidate.ProfileCandidate, error) {
	plan, err := resolve(request, scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, cli := plan.environment, plan.cli
	if predicateReference.Adapter == "" {
		predicateReference = clcontract.LegacyPortableReferenceForMode(request.Mode)
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment.Values, clruntime.ForLegacyRequest(request))
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	var definitionDigest string
	definition, definitionDigest, err = definition.Snapshot()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize: func(data json.RawMessage, now time.Time) (providerprofile.PreparedProfile, error) {
			return plan.portable(definitionDigest, data, now, predicateReference)
		},
	}, nil
}

func (plan launch) portable(definitionDigest string, data json.RawMessage, now time.Time, predicateReference predicateref.PredicateRef) (providerprofile.PreparedProfile, error) {
	runtime, proofErr := clruntime.RuntimeOnly(plan.cli, definitionDigest, data)
	if proofErr != nil {
		return providerprofile.PreparedProfile{}, proofErr
	}
	effective, err := clpolicy.FinalizePortable(plan.request, plan.environment, plan.sources, now)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return plan.build(predicateReference, runtime.Version, effective)
}
