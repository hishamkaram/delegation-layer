package effective_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/policyfixture"
)

func TestValidateEffectiveConfigPolicy(t *testing.T) {
	base := effectivepolicy.EffectiveConfig{Containment: "workspace", Approval: "never", Digest: policyfixture.Digest, Policy: policyfixture.Details()}
	if err := effectivepolicy.ValidateEffectiveConfig(base); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		mutate func(*effectivepolicy.PolicyDetails)
	}{
		{"profile-revision", func(p *effectivepolicy.PolicyDetails) { p.ProfileRevision = " " }},
		{"invalid-utf8-profile", func(p *effectivepolicy.PolicyDetails) { p.ProfileRevision = string([]byte{0xff}) }},
		{"runtime-digest", func(p *effectivepolicy.PolicyDetails) { p.RuntimeSHA256 = "invalid" }},
		{"relative-workspace", func(p *effectivepolicy.PolicyDetails) { p.Workspace = "workspace" }},
		{"unclean-workspace", func(p *effectivepolicy.PolicyDetails) { p.Workspace = "/workspace/../workspace" }},
		{"relative-root", func(p *effectivepolicy.PolicyDetails) { p.WritableRoots[0] = "relative" }},
		{"unsorted-roots", func(p *effectivepolicy.PolicyDetails) {
			p.WritableRoots[0], p.WritableRoots[1] = p.WritableRoots[1], p.WritableRoots[0]
		}},
		{"duplicate-root", func(p *effectivepolicy.PolicyDetails) { p.WritableRoots[1] = p.WritableRoots[0] }},
		{"too-many-roots", func(p *effectivepolicy.PolicyDetails) {
			p.WritableRoots = make([]string, effectivepolicy.MaxPolicyWritableRoots+1)
		}},
		{"relative-source", func(p *effectivepolicy.PolicyDetails) { p.Sources[0].Path = "relative" }},
		{"blank-source-kind", func(p *effectivepolicy.PolicyDetails) { p.Sources[0].Kind = "" }},
		{"invalid-utf8-source-kind", func(p *effectivepolicy.PolicyDetails) { p.Sources[0].Kind = string([]byte{0xff}) }},
		{"unsorted-sources", func(p *effectivepolicy.PolicyDetails) { p.Sources[0], p.Sources[1] = p.Sources[1], p.Sources[0] }},
		{"duplicate-source-identity", func(p *effectivepolicy.PolicyDetails) { p.Sources[1].Kind = p.Sources[0].Kind }},
		{"present-source-digest", func(p *effectivepolicy.PolicyDetails) { p.Sources[0].SHA256 = "invalid" }},
		{"absent-source-digest", func(p *effectivepolicy.PolicyDetails) { p.Sources[2].SHA256 = policyfixture.Digest }},
		{"too-many-sources", func(p *effectivepolicy.PolicyDetails) {
			p.Sources = make([]effectivepolicy.PolicySourceDigest, effectivepolicy.MaxPolicySources+1)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := *policyfixture.Details()
			tc.mutate(&policy)
			candidate := base
			candidate.Policy = &policy
			if err := effectivepolicy.ValidateEffectiveConfig(candidate); err == nil {
				t.Fatal("invalid effective policy accepted")
			}
		})
	}
}

func TestEffectiveConfigPolicyJSONAndLegacyBytes(t *testing.T) {
	legacy := effectivepolicy.EffectiveConfig{Containment: "workspace", Approval: "never", Digest: policyfixture.Digest}
	encoded, err := controlrecord.MarshalCanonical(legacy)
	if err != nil {
		t.Fatal(err)
	}
	expected := []byte(fmt.Sprintf("{\"containment\":\"workspace\",\"approval\":\"never\",\"digest\":\"%s\"}\n", policyfixture.Digest))
	if !bytes.Equal(encoded, expected) {
		t.Fatalf("legacy effective config encoding changed: %s", encoded)
	}

	withPolicy := legacy
	withPolicy.Policy = policyfixture.Details()
	encoded, err = controlrecord.MarshalCanonical(withPolicy)
	if err != nil {
		t.Fatal(err)
	}
	var decoded effectivepolicy.EffectiveConfig
	if err := controlrecord.DecodeStrict(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !effectivepolicy.CompareEffectiveConfigs(withPolicy, decoded) {
		t.Fatal("policy effective config did not round-trip semantically")
	}
	if !strings.Contains(string(encoded), `"profile_revision":"agy-baseline-v1"`) || !strings.Contains(string(encoded), `"writable_roots"`) {
		t.Fatalf("policy details missing from encoded effective config: %s", encoded)
	}
}

func TestCompareEffectiveConfigsAndClone(t *testing.T) {
	original := effectivepolicy.EffectiveConfig{Containment: "workspace", Approval: "never", Digest: policyfixture.Digest, Policy: policyfixture.Details()}
	cloned := effectivepolicy.CloneEffectiveConfig(original)
	if !effectivepolicy.CompareEffectiveConfigs(original, cloned) {
		t.Fatal("cloned effective config differs")
	}
	cloned.Policy.WritableRoots[0] = "/workspace/changed"
	cloned.Policy.Sources[0].Path = "/config/changed"
	if original.Policy.WritableRoots[0] == cloned.Policy.WritableRoots[0] || original.Policy.Sources[0].Path == cloned.Policy.Sources[0].Path {
		t.Fatal("policy slices were not deeply cloned")
	}
	if effectivepolicy.CompareEffectiveConfigs(original, cloned) {
		t.Fatal("changed policy compared equal")
	}

	nilCollections := *policyfixture.Details()
	nilCollections.WritableRoots = nil
	nilCollections.Sources = nil
	emptyCollections := *policyfixture.Details()
	emptyCollections.WritableRoots = []string{}
	emptyCollections.Sources = []effectivepolicy.PolicySourceDigest{}
	left := original
	left.Policy = &nilCollections
	right := original
	right.Policy = &emptyCollections
	if !effectivepolicy.CompareEffectiveConfigs(left, right) {
		t.Fatal("nil and empty optional policy collections should compare equal")
	}

	withoutPolicy := original
	withoutPolicy.Policy = nil
	if effectivepolicy.CompareEffectiveConfigs(withoutPolicy, original) {
		t.Fatal("absent and present policy details should not compare equal")
	}
	if !effectivepolicy.CompareEffectiveConfigs(withoutPolicy, withoutPolicy) {
		t.Fatal("nil policy details should compare equal")
	}
}

func TestCompareEffectiveConfigContractSeparatesRuntimeIdentity(t *testing.T) {
	base := effectivepolicy.EffectiveConfig{Containment: "workspace", Approval: "never", Digest: policyfixture.Digest, Policy: policyfixture.Details()}
	runtimeDrift := effectivepolicy.CloneEffectiveConfig(base)
	runtimeDrift.Digest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	runtimeDrift.Policy.RuntimeSHA256 = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	if !effectivepolicy.CompareEffectiveConfigContract(base, runtimeDrift) {
		t.Fatal("runtime identity drift changed the immutable effective policy contract")
	}

	cases := []struct {
		name   string
		mutate func(*effectivepolicy.EffectiveConfig)
	}{
		{"containment", func(config *effectivepolicy.EffectiveConfig) { config.Containment = "workspace-write" }},
		{"approval", func(config *effectivepolicy.EffectiveConfig) { config.Approval = "accept-edits" }},
		{"profile-revision", func(config *effectivepolicy.EffectiveConfig) { config.Policy.ProfileRevision = "changed" }},
		{"workspace", func(config *effectivepolicy.EffectiveConfig) { config.Policy.Workspace = "/other" }},
		{"writable-root", func(config *effectivepolicy.EffectiveConfig) { config.Policy.WritableRoots[0] = "/other" }},
		{"source", func(config *effectivepolicy.EffectiveConfig) {
			config.Policy.Sources[0].SHA256 = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed := effectivepolicy.CloneEffectiveConfig(base)
			tc.mutate(&changed)
			if effectivepolicy.CompareEffectiveConfigContract(base, changed) {
				t.Fatal("immutable policy drift was accepted")
			}
		})
	}

	legacy := effectivepolicy.EffectiveConfig{Containment: base.Containment, Approval: base.Approval, Digest: base.Digest}
	legacyChanged := legacy
	legacyChanged.Digest = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	if effectivepolicy.CompareEffectiveConfigContract(legacy, legacyChanged) {
		t.Fatal("legacy effective configuration digest drift was accepted")
	}
}

func TestPolicyRuntimeDigestIsOptionalObservation(t *testing.T) {
	config := effectivepolicy.EffectiveConfig{Containment: "workspace", Approval: "never", Digest: policyfixture.Digest, Policy: policyfixture.Details()}
	config.Policy.RuntimeSHA256 = ""
	if err := effectivepolicy.ValidateEffectiveConfig(config); err != nil {
		t.Fatalf("policy without provider runtime digest rejected: %v", err)
	}
	observed := effectivepolicy.CloneEffectiveConfig(config)
	observed.Policy.RuntimeSHA256 = policyfixture.Digest
	if effectivepolicy.CompareEffectiveConfigs(config, observed) {
		t.Fatal("absent and present provider runtime digests compared equal")
	}
	for _, digest := range []string{" ", "invalid", strings.ToUpper(policyfixture.Digest)} {
		config.Policy.RuntimeSHA256 = digest
		if err := effectivepolicy.ValidateEffectiveConfig(config); err == nil {
			t.Fatalf("malformed present policy runtime digest %q was accepted", digest)
		}
	}
}
