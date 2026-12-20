package policy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	cloauth "github.com/hishamkaram/delegation-layer/internal/provider/claude/oauth"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func FinalizePortable(request taskspec.TaskRecord, environment clenv.Profile, sources []effectivepolicy.PolicySourceDigest, now time.Time) (effectivepolicy.EffectiveConfig, error) {
	if _, err := request.ExecutionBudget(); now.IsZero() || err != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: invalid runtime inspection boundary", clcontract.ErrUnsupportedProfile)
	}
	if err := providercontract.ValidateOptionalExecutableSHA256(environment.RuntimeSHA256); err != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: runtime identity: %w", clcontract.ErrUnsupportedProfile, err)
	}
	sources = slices.Clone(sources)
	sortSources(sources)
	return effectiveConfig(request, environment, sources)
}

// legacyPolicyWindow returns the finite budget the historical OAuth policy
// proof must outlast. That proof is a credential expiry check over the whole
// task, so an unlimited budget cannot satisfy it; it is refused explicitly
// rather than given an invented deadline or moved to another profile.
func LegacyPolicyWindow(request taskspec.TaskRecord) (time.Duration, error) {
	budget, err := request.ExecutionBudget()
	if err != nil {
		return 0, clcontract.UnsupportedNativeFacts()
	}
	window, finite := budget.Finite()
	if !finite {
		return 0, fmt.Errorf("%w: the historical Claude OAuth policy proof requires a finite task budget", clcontract.ErrUnsupportedProfile)
	}
	return window, nil
}

func FinalizeLegacy(request taskspec.TaskRecord, environment clenv.Profile, sources []effectivepolicy.PolicySourceDigest, definitionDigest string, data json.RawMessage, now time.Time, historicalProof ...*effectivepolicy.PolicySourceDigest) (effectivepolicy.EffectiveConfig, error) {
	window, err := LegacyPolicyWindow(request)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	if now.IsZero() || taskdigest.ValidateSHA256(definitionDigest) != nil {
		return effectivepolicy.EffectiveConfig{}, clcontract.UnsupportedNativeFacts()
	}
	facts, err := cloauth.DecodePolicyFacts(data, now.Add(window).Add(cloauth.RefreshMargin))
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	proofSource, err := nativePolicyProofSource(definitionDigest, facts, historicalProof...)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	sources = append(slices.Clone(sources), proofSource)
	sortSources(sources)
	if err = providercontract.ValidateOptionalExecutableSHA256(environment.RuntimeSHA256); err != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: runtime identity: %w", clcontract.ErrUnsupportedProfile, err)
	}
	return effectiveConfig(request, environment, sources)
}

func effectiveConfig(request taskspec.TaskRecord, environment clenv.Profile, sources []effectivepolicy.PolicySourceDigest) (effectivepolicy.EffectiveConfig, error) {
	profileRevision, approval := clcontract.ProfileRevision, "dontAsk"
	if request.Mode == clcontract.WorkspaceWriteMode {
		profileRevision, approval = clcontract.WorkspaceWriteProfileRevision, "acceptEdits"
	}
	effective := effectivepolicy.EffectiveConfig{Containment: request.Mode, Approval: approval, Policy: &effectivepolicy.PolicyDetails{
		ProfileRevision: profileRevision, RuntimeSHA256: environment.RuntimeSHA256,
		Workspace: request.CanonicalCwd, WritableRoots: slices.Clone(environment.WritableRoots), Sources: sources,
	}}
	encoded, err := controlrecord.MarshalCanonical(effective)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	effective.Digest = taskdigest.ComputeSHA256(encoded)
	if err = effectivepolicy.ValidateEffectiveConfig(effective); err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	return effective, nil
}

func sortSources(sources []effectivepolicy.PolicySourceDigest) {
	slices.SortFunc(sources, func(a, b effectivepolicy.PolicySourceDigest) int {
		if order := cmp.Compare(a.Path, b.Path); order != 0 {
			return order
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
}
