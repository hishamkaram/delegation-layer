package policy

import (
	"testing"

	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestLegacyNativePolicyMarkerIsRecognizedForExistingTasks(t *testing.T) {
	without := taskmeta.MetaRecord{EffectiveConfig: effectivepolicy.EffectiveConfig{Policy: &effectivepolicy.PolicyDetails{Sources: []effectivepolicy.PolicySourceDigest{{Kind: "claude-user-settings", Present: true}}}}}
	if HasLegacyNativePolicy(without) {
		t.Fatal("ordinary portable policy was classified as legacy")
	}
	with := taskmeta.MetaRecord{EffectiveConfig: effectivepolicy.EffectiveConfig{Policy: &effectivepolicy.PolicyDetails{Sources: []effectivepolicy.PolicySourceDigest{{Kind: "native-oauth-policy-proof", Present: true}}}}}
	if !HasLegacyNativePolicy(with) {
		t.Fatal("legacy native policy marker was not recognized")
	}
}
