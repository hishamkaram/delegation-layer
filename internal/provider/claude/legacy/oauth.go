package legacy

import (
	"encoding/json"
	"slices"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacykey "github.com/hishamkaram/delegation-layer/internal/provider/claude/legacykey"
	cloauth "github.com/hishamkaram/delegation-layer/internal/provider/claude/oauth"
	clpolicy "github.com/hishamkaram/delegation-layer/internal/provider/claude/policy"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func OAuth(request taskspec.TaskRecord, predicateReference predicateref.PredicateRef, scope []string, historicalProof ...*effectivepolicy.PolicySourceDigest) (providercandidate.ProfileCandidate, error) {
	if _, err := clpolicy.LegacyPolicyWindow(request); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	plan, err := resolve(request, scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, cli := plan.environment, plan.cli
	if err = cllegacykey.Verify(environment); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	definition, err := cloauth.Inspection(environment)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	requirements := clruntime.ForLegacyRequest(request)
	definition.Runtime = &providerinspection.RuntimeProbeDefinition{
		Executable:       cli.Path,
		ExecutableSHA256: cli.SHA256,
		Directory:        request.CanonicalCwd,
		Environment:      slices.Clone(environment.Values),
		HelpArgs:         slices.Clone(requirements.HelpArgs),
		RequiredFlags:    slices.Clone(requirements.RequiredFlags),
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
			return plan.oauth(definitionDigest, predicateReference, data, now, historicalProof...)
		},
	}, nil
}

func (plan launch) oauth(definitionDigest string, predicateReference predicateref.PredicateRef, data json.RawMessage, now time.Time, historicalProof ...*effectivepolicy.PolicySourceDigest) (providerprofile.PreparedProfile, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || facts.Runtime == nil || len(facts.Native) == 0 || facts.Runtime.Executable != plan.cli.Path || facts.Runtime.SHA256 != plan.cli.SHA256 {
		return providerprofile.PreparedProfile{}, clcontract.UnsupportedNativeFacts()
	}
	effective, err := clpolicy.FinalizeLegacy(plan.request, plan.environment, plan.sources, definitionDigest, facts.Native, now, historicalProof...)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return plan.build(predicateReference, facts.Runtime.Version, effective)
}
