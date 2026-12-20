package policy

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cloauth "github.com/hishamkaram/delegation-layer/internal/provider/claude/oauth"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func HasLegacyNativePolicy(meta taskmeta.MetaRecord) bool {
	if meta.EffectiveConfig.Policy == nil {
		return false
	}
	for _, source := range meta.EffectiveConfig.Policy.Sources {
		if source.Kind == "native-oauth-policy-proof" && source.Present {
			return true
		}
	}
	return false
}

func LegacyPolicyProof(meta taskmeta.MetaRecord) *effectivepolicy.PolicySourceDigest {
	if meta.EffectiveConfig.Policy == nil {
		return nil
	}
	for _, source := range meta.EffectiveConfig.Policy.Sources {
		if source.Path == cloauth.CredentialHelper && source.Kind == "native-oauth-policy-proof" && source.Present {
			proof := source
			return &proof
		}
	}
	return nil
}

func nativePolicyProofSource(definitionDigest string, facts cloauth.PolicyFacts, historicalProof ...*effectivepolicy.PolicySourceDigest) (effectivepolicy.PolicySourceDigest, error) {
	if len(historicalProof) > 0 && historicalProof[0] != nil {
		proof := *historicalProof[0]
		if proof.Path != cloauth.CredentialHelper || proof.Kind != "native-oauth-policy-proof" || !proof.Present || taskdigest.ValidateSHA256(proof.SHA256) != nil {
			return effectivepolicy.PolicySourceDigest{}, clcontract.UnsupportedNativeFacts()
		}
		return proof, nil
	}
	proof, err := controlrecord.MarshalCanonical(struct {
		Revision         string              `json:"revision"`
		DefinitionSHA256 string              `json:"definition_sha256"`
		Facts            cloauth.PolicyFacts `json:"facts"`
	}{cloauth.InspectionRevision, definitionDigest, facts})
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, clcontract.UnsupportedNativeFacts()
	}
	return effectivepolicy.PolicySourceDigest{
		Path: cloauth.CredentialHelper, Kind: "native-oauth-policy-proof", Present: true, SHA256: taskdigest.ComputeSHA256(proof),
	}, nil
}
