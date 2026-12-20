package policy

import (
	"strings"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	pimodel "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy/model"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func TestInspectPolicySourcesIncludesNativePolicyFiles(t *testing.T) {
	workspace := pifixture.CanonicalTempDir(t)
	sources, err := InspectPolicySources(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 4 || sources[0].Path >= sources[1].Path || sources[1].Path >= sources[2].Path || sources[2].Path >= sources[3].Path {
		t.Fatalf("sources=%+v", sources)
	}
}

func TestEffectivePolicyBindsModelsConfigDigest(t *testing.T) {
	request := pifixture.Request(picontract.ModeReadOnly)
	environment := pienv.Profile{WritableRoots: []string{"/tmp"}}
	runtimeSHA256 := strings.Repeat("a", 64)
	firstSource := effectivepolicy.PolicySourceDigest{Path: "/agent/models.json", Kind: pimodel.Kind, Present: true, SHA256: strings.Repeat("b", 64)}
	secondSource := firstSource
	secondSource.SHA256 = strings.Repeat("c", 64)
	first, err := EffectivePolicy(request, environment, runtimeSHA256, []effectivepolicy.PolicySourceDigest{firstSource})
	if err != nil {
		t.Fatal(err)
	}
	second, err := EffectivePolicy(request, environment, runtimeSHA256, []effectivepolicy.PolicySourceDigest{secondSource})
	if err != nil {
		t.Fatal(err)
	}
	if effectivepolicy.CompareEffectiveConfigs(first, second) || first.Digest == second.Digest {
		t.Fatal("models config digest change did not alter effective policy")
	}
}
