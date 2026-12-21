package profile_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestPreparedProfileValidateRejectsNonEmptyBindingSlots(t *testing.T) {
	request := profilefixture.Request()
	plan := profilefixture.ArtifactPlan(request)
	plan.Arguments[1] = "ambient-settings.json"
	profile := providerprofile.PreparedProfile{Plan: plan, ObservedVersion: "provider-1", Effective: effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config"))}}
	if err := profile.Validate(request); err == nil {
		t.Fatal("non-empty input binding slot was accepted")
	}
	plan = profilefixture.ArtifactPlan(request)
	plan.Arguments[5] = "ambient-answer.txt"
	profile.Plan = plan
	if err := profile.Validate(request); err == nil {
		t.Fatal("non-empty output binding slot was accepted")
	}
}

func TestPreparedProfileMatchesInputContentAndOutputDeclarations(t *testing.T) {
	request := profilefixture.Request()
	plan := profilefixture.ArtifactPlan(request)
	profile := providerprofile.PreparedProfile{Plan: plan, ObservedVersion: "provider-1", Effective: effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config")), Policy: &effectivepolicy.PolicyDetails{ProfileRevision: "fixture-v1", RuntimeSHA256: taskdigest.ComputeSHA256([]byte("runtime")), Workspace: "/workspace", WritableRoots: []string{"/runtime"}, Sources: []effectivepolicy.PolicySourceDigest{{Path: "/etc/provider/config", Kind: "fixture-source", Present: true, SHA256: taskdigest.ComputeSHA256([]byte("source"))}}}}, WritableRoots: []string{"/runtime"}}
	meta := taskmeta.MetaRecord{ProviderExecutable: plan.Executable, ProviderVersion: profile.ObservedVersion, EffectiveConfig: effectivepolicy.CloneEffectiveConfig(profile.Effective), Containment: profile.Effective.Containment, Approval: profile.Effective.Approval, Predicate: plan.Predicate, InputFiles: []launchfiles.InputFile{{Name: "settings.json", ArgumentIndex: 1, Content: `{"mode":"read-only"}`}}, OutputArtifacts: []launchfiles.OutputArtifact{{Name: "answer.txt", ArgumentIndex: 5}}, OutputWriterContract: launchfiles.OutputWriterProcessExitEOF}
	if err := profile.Matches(request, meta); err != nil {
		t.Fatal(err)
	}
	profile.Plan.Executable = "/opt/provider-new"
	profile.ObservedVersion = "provider-2"
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("runtime executable/version drift bypassed the strict profile match")
	}
	profile.Plan.Environment = []string{"PATH=/bin"}
	meta.Environment = []string{"PATH=/bin"}
	if err := profile.MatchesWithRuntimeRefresh(request, meta); err != nil {
		t.Fatalf("runtime executable/version drift was rejected after refresh: %v", err)
	}
	profile.Plan = plan
	profile.ObservedVersion = meta.ProviderVersion
	meta.Environment = []string{"HOME=/different"}
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("changed launch environment matched immutable metadata")
	}
	meta.Environment = nil
	meta.EffectiveConfig.Digest = taskdigest.ComputeSHA256([]byte("legacy-policy"))
	if err := profile.Matches(request, meta); err != nil {
		t.Fatalf("legacy metadata without a launch environment was rejected: %v", err)
	}
	if !errors.Is(profile.MatchesWithRuntimeRefresh(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("runtime refresh accepted legacy metadata without a launch environment")
	}
	meta.EffectiveConfig.Policy.Sources[0].SHA256 = taskdigest.ComputeSHA256([]byte("changed-source"))
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("changed policy source matched legacy metadata")
	}
	meta.EffectiveConfig.Policy.Sources[0].SHA256 = profile.Effective.Policy.Sources[0].SHA256
	if err := profile.Matches(request, meta); err != nil {
		t.Fatalf("legacy writable-root baseline did not match: %v", err)
	}
	profile.WritableRoots = []string{"/changed-runtime"}
	profile.Effective.Policy.WritableRoots = []string{"/changed-runtime"}
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("changed legacy writable-root policy matched immutable metadata")
	}
	profile.WritableRoots = []string{"/runtime"}
	profile.Effective.Policy.WritableRoots = []string{"/runtime"}
	if err := profile.Matches(request, meta); err != nil {
		t.Fatalf("input-content baseline did not match: %v", err)
	}
	profile.Plan.InputFiles[0].Content = `{"mode":"workspace-write"}`
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("changed input content matched immutable metadata")
	}
	profile.Plan = profilefixture.ArtifactPlan(request)
	if err := profile.Matches(request, meta); err != nil {
		t.Fatalf("output-writer baseline did not match: %v", err)
	}
	meta.OutputWriterContract = ""
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("changed output writer contract matched immutable metadata")
	}
}

func TestPreparedProfileRuntimeRefreshPreservesRecordedEmptyEnvironment(t *testing.T) {
	request := profilefixture.Request()
	plan := profilefixture.ArtifactPlan(request)
	profile := providerprofile.PreparedProfile{
		Plan:            plan,
		ObservedVersion: "provider-1",
		Effective: effectivepolicy.EffectiveConfig{
			Containment: "read-only",
			Approval:    "never",
			Digest:      taskdigest.ComputeSHA256([]byte("config")),
			Policy: &effectivepolicy.PolicyDetails{
				ProfileRevision: "fixture-v1",
				RuntimeSHA256:   taskdigest.ComputeSHA256([]byte("runtime")),
				Workspace:       "/workspace",
				WritableRoots:   []string{"/runtime"},
			},
		},
		WritableRoots: []string{"/runtime"},
	}
	meta := taskmeta.MetaRecord{
		ProviderExecutable:   plan.Executable,
		ProviderVersion:      profile.ObservedVersion,
		EnvironmentRecorded:  true,
		EffectiveConfig:      effectivepolicy.CloneEffectiveConfig(profile.Effective),
		Containment:          profile.Effective.Containment,
		Approval:             profile.Effective.Approval,
		Predicate:            plan.Predicate,
		InputFiles:           plan.InputFiles,
		OutputArtifacts:      plan.OutputArtifacts,
		OutputWriterContract: plan.OutputWriterContract,
	}
	if err := profile.Matches(request, meta); err != nil {
		t.Fatalf("explicit empty environment did not match its admitted policy: %v", err)
	}
	profile.Effective.Digest = taskdigest.ComputeSHA256([]byte("changed-policy"))
	if !errors.Is(profile.Matches(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("explicit empty environment allowed an effective policy digest change")
	}
	profile.Plan.Environment = []string{"PROVIDER_RUNTIME_CHANGED=1"}
	if !errors.Is(profile.MatchesWithRuntimeRefresh(request, meta), taskfault.ErrIdentityMismatch) {
		t.Fatal("runtime refresh accepted a changed environment for an explicitly recorded empty environment")
	}
}
