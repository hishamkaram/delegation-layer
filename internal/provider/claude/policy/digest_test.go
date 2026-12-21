package policy

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	cloauthfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/oauthfixture"
	cloauth "github.com/hishamkaram/delegation-layer/internal/provider/claude/oauth"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPolicyDigestBindsFactsWithoutObservationTime(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	facts, err := cloauth.Project(cloauthfixture.Native(t, "team", now.Add(time.Hour).UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Budget: "1m0s"}, BudgetNanos: int64(time.Minute)}
	environment := clenv.Profile{WritableRoots: []string{"/home/test/.claude"}, RuntimeSHA256: strings.Repeat("c", 64)}
	digest := strings.Repeat("a", 64)
	first, err := FinalizeLegacy(request, environment, nil, digest, facts, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := FinalizeLegacy(request, environment, nil, digest, facts, now.Add(time.Second))
	if err != nil || !effectivepolicy.CompareEffectiveConfigs(first, second) {
		t.Fatal("observation timestamp changed effective policy")
	}
	changed, err := FinalizeLegacy(request, environment, nil, strings.Repeat("b", 64), facts, now)
	if err != nil || effectivepolicy.CompareEffectiveConfigs(first, changed) {
		t.Fatal("definition drift was not bound")
	}
	if _, err = FinalizeLegacy(request, environment, nil, digest, facts, now.Add(59*time.Minute)); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatal("auth horizon omitted budget and refresh margin")
	}
}

func TestPolicyDigestPreservesHistoricalProofAcrossRuntimeRefresh(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	facts, err := cloauth.Project(cloauthfixture.Native(t, "team", now.Add(time.Hour).UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Budget: "1m0s"}, BudgetNanos: int64(time.Minute)}
	environment := clenv.Profile{WritableRoots: []string{"/home/test/.claude"}, RuntimeSHA256: strings.Repeat("c", 64)}
	old, err := FinalizeLegacy(request, environment, nil, strings.Repeat("a", 64), facts, now)
	if err != nil {
		t.Fatal(err)
	}
	var historical *effectivepolicy.PolicySourceDigest
	for _, source := range old.Policy.Sources {
		if source.Kind == "native-oauth-policy-proof" {
			copy := source
			historical = &copy
		}
	}
	if historical == nil {
		t.Fatal("native policy proof source was not recorded")
	}
	refreshed, err := FinalizeLegacy(request, environment, nil, strings.Repeat("b", 64), facts, now, historical)
	if err != nil {
		t.Fatal(err)
	}
	if !effectivepolicy.CompareEffectiveConfigContract(old, refreshed) {
		t.Fatalf("runtime refresh changed the historical policy contract: old=%+v refreshed=%+v", old, refreshed)
	}
	if !slices.Equal(old.Policy.Sources, refreshed.Policy.Sources) {
		t.Fatalf("runtime refresh changed the native proof source: old=%+v refreshed=%+v", old.Policy.Sources, refreshed.Policy.Sources)
	}
}

func TestWorkspaceWritePolicyUsesNativeWriteMode(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	facts, err := cloauth.Project(cloauthfixture.Native(t, "team", now.Add(time.Hour).UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{CanonicalCwd: "/workspace", Mode: clcontract.WorkspaceWriteMode, RequestedConfig: taskrequest.TaskConfig{Permission: clcontract.WorkspaceWriteMode, Budget: "1m0s"}, BudgetNanos: int64(time.Minute)}
	environment := clenv.Profile{WritableRoots: []string{"/home/test/.claude"}, RuntimeSHA256: strings.Repeat("c", 64)}
	effective, err := FinalizeLegacy(request, environment, nil, strings.Repeat("a", 64), facts, now)
	if err != nil {
		t.Fatal(err)
	}
	if effective.Containment != clcontract.WorkspaceWriteMode || effective.Approval != "acceptEdits" || effective.Policy == nil || effective.Policy.ProfileRevision != clcontract.WorkspaceWriteProfileRevision {
		t.Fatalf("workspace-write effective policy=%+v", effective)
	}
}
