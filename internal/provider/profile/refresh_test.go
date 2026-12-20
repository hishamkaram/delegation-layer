package profile_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/internal/deferredfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type preparedProfileMutationCase struct {
	name            string
	mutate          func(*providerprofile.PreparedProfile, *taskmeta.MetaRecord)
	wantIdentityErr bool
}

func TestPreparedProfileMatchesRequiresExactPendingMarkerAndImmutablePolicy(t *testing.T) {
	fixture := deferredfixture.New(t)
	profile := providerprofile.Clone(fixture.Pending)
	meta := deferredfixture.Meta(profile, true)
	if err := profile.Matches(fixture.Request, meta); err != nil {
		t.Fatalf("valid pending profile did not match exact metadata: %v", err)
	}

	cases := []preparedProfileMutationCase{
		{
			name: "missing pending marker",
			mutate: func(_ *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) {
				meta.RuntimePreflightSHA256 = ""
			},
		},
		{
			name:            "different pending marker",
			wantIdentityErr: true,
			mutate: func(_ *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) {
				meta.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-capability"))
			},
		},
		{
			name:            "environment",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.Environment = []string{"LANG=C", "CHANGED=1"}
			},
		},
		{
			name:            "effective policy",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Digest = taskdigest.ComputeSHA256([]byte("changed-policy"))
			},
		},
		{
			name:            "policy workspace",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Policy.Workspace = "/other-workspace"
			},
		},
		{
			name:            "predicate",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.Predicate.Version = "2"
				profile.Plan.Predicate.SHA256 = taskdigest.ComputeSHA256([]byte("changed-predicate"))
			},
		},
		{
			name:            "input artifact",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.InputFiles[0].Content = "changed"
			},
		},
		{
			name:            "output writer",
			wantIdentityErr: true,
			mutate: func(_ *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) {
				meta.OutputWriterContract = ""
			},
		},
	}
	assertPreparedProfileMutationCases(t, fixture.Request, profile, meta, cases, func(profile *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) error {
		return profile.Matches(fixture.Request, *meta)
	})
}

func TestPreparedProfileMatchesWithRuntimeRefreshPreservesImmutableContract(t *testing.T) {
	fixture := deferredfixture.New(t)
	meta := deferredfixture.Meta(fixture.Finalized, false)
	refreshed := providerprofile.Clone(fixture.Finalized)
	refreshed.Plan.Executable = "/opt/provider-v2"
	refreshed.Plan.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("provider-v2"))
	refreshed.ObservedVersion = "provider-v2"
	refreshed.Plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: refreshed.Plan.Executable,
		Version:    refreshed.ObservedVersion,
		SHA256:     refreshed.Plan.ExecutableSHA256,
	}
	refreshed.Effective.Digest = taskdigest.ComputeSHA256([]byte("effective-policy-v2"))
	refreshed.Effective.Policy.RuntimeSHA256 = taskdigest.ComputeSHA256([]byte("provider-runtime-v2"))
	if err := refreshed.Matches(fixture.Request, meta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("strict startup matching accepted a changed runtime: %v", err)
	}
	if err := refreshed.MatchesWithRuntimeRefresh(fixture.Request, meta); err != nil {
		t.Fatalf("valid observed runtime refresh was rejected: %v", err)
	}

	cases := runtimeRefreshProfileMutationCases()
	assertPreparedProfileMutationCases(t, fixture.Request, refreshed, meta, cases, func(profile *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) error {
		return profile.MatchesWithRuntimeRefresh(fixture.Request, *meta)
	})
}

func runtimeRefreshProfileMutationCases() []preparedProfileMutationCase {
	return []preparedProfileMutationCase{
		{
			name:            "environment",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.Environment = []string{"LANG=C", "CHANGED=1"}
			},
		},
		{
			name:            "containment",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Containment = "workspace-write"
			},
		},
		{
			name:            "approval",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Approval = "accept-edits"
			},
		},
		{
			name:            "policy workspace",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Policy.Workspace = "/other-workspace"
			},
		},
		{
			name:            "policy writable roots",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.WritableRoots = []string{"/other-runtime"}
				profile.Effective.Policy.WritableRoots = []string{"/other-runtime"}
			},
		},
		{
			name:            "policy source",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Effective.Policy.Sources[0].SHA256 = taskdigest.ComputeSHA256([]byte("changed-source"))
			},
		},
		{
			name:            "predicate",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.Predicate.Version = "2"
				profile.Plan.Predicate.SHA256 = taskdigest.ComputeSHA256([]byte("changed-predicate"))
			},
		},
		{
			name:            "input artifact",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.InputFiles[0].Content = "changed"
			},
		},
		{
			name:            "output artifact",
			wantIdentityErr: true,
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.Plan.OutputArtifacts[0].Name = "changed-output"
			},
		},
		{
			name:            "writer contract",
			wantIdentityErr: true,
			mutate: func(_ *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) {
				meta.OutputWriterContract = ""
			},
		},
	}
}

func assertPreparedProfileMutationCases(
	t *testing.T,
	Request taskspec.TaskRecord,
	profile providerprofile.PreparedProfile,
	meta taskmeta.MetaRecord,
	cases []preparedProfileMutationCase,
	match func(*providerprofile.PreparedProfile, *taskmeta.MetaRecord) error,
) {
	t.Helper()
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			current := providerprofile.Clone(profile)
			currentMeta := meta
			testCase.mutate(&current, &currentMeta)
			err := match(&current, &currentMeta)
			if err == nil {
				t.Fatal("immutable launch contract was accepted")
			}
			if testCase.wantIdentityErr && !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("immutable launch contract error=%v, want identity mismatch", err)
			}
		})
	}
}

func TestPreparedProfileMatchesPendingRuntimeRefreshAllowsCompatibleUpgrade(t *testing.T) {
	fixture := deferredfixture.New(t)
	meta := deferredfixture.Meta(fixture.Pending, true)
	refreshed := pendingRuntimeRefreshProfile(fixture)
	if err := refreshed.MatchesPendingRuntimeRefresh(fixture.Request, meta); err != nil {
		t.Fatalf("compatible pending runtime refresh was rejected: %v", err)
	}
	if refreshed.RuntimePreflightSHA256 != fixture.Capability || refreshed.Plan.RuntimePreflightSHA256 != fixture.Capability || refreshed.ObservedVersion != "" || refreshed.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) {
		t.Fatalf("pending runtime authority changed during matching: %+v", refreshed)
	}
	if meta.RuntimePreflightSHA256 != fixture.Capability || meta.ProviderVersion != "" {
		t.Fatalf("pending metadata lost its marker or empty version: %+v", meta)
	}
	if err := refreshed.MatchesWithRuntimeRefresh(fixture.Request, meta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("strict launch matching accepted a pending compatible refresh: %v", err)
	}
}

func TestPreparedProfileMatchesPendingRuntimeRefreshPreservesImmutableContract(t *testing.T) {
	fixture := deferredfixture.New(t)
	meta := deferredfixture.Meta(fixture.Pending, true)
	// Raw argv consistency belongs to execution preflight in TestPendingRuntimeRefreshPreservesAdmittedLaunchContract; MetaRecord owns these persisted artifact bindings.
	cases := []struct {
		name   string
		mutate func(*providerprofile.PreparedProfile)
	}{
		{
			name: "input artifact binding",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.InputFiles[0].ArgumentIndex = 3
			},
		},
		{
			name: "output artifact binding",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.OutputArtifacts[0].ArgumentIndex = 3
			},
		},
		{
			name: "policy",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Effective.Policy.Workspace = "/other-workspace"
			},
		},
		{
			name: "environment",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Environment = []string{"LANG=C", "CHANGED=1"}
			},
		},
		{
			name: "predicate",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Predicate.Version = "2"
				profile.Plan.Predicate.SHA256 = taskdigest.ComputeSHA256([]byte("changed-predicate"))
			},
		},
		{
			name: "outputs",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.OutputArtifacts[0].Name = "changed-output"
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			refreshed := pendingRuntimeRefreshProfile(fixture)
			testCase.mutate(&refreshed)
			if err := refreshed.MatchesPendingRuntimeRefresh(fixture.Request, meta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("immutable pending contract error=%v, want identity mismatch", err)
			}
		})
	}
}

func TestPreparedProfileMatchesPendingRuntimeRefreshRequiresExactMarker(t *testing.T) {
	fixture := deferredfixture.New(t)
	profile := pendingRuntimeRefreshProfile(fixture)
	meta := deferredfixture.Meta(fixture.Pending, true)
	cases := []struct {
		name   string
		mutate func(*providerprofile.PreparedProfile, *taskmeta.MetaRecord)
	}{
		{
			name: "profile marker missing",
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.RuntimePreflightSHA256 = ""
			},
		},
		{
			name: "metadata marker missing",
			mutate: func(_ *providerprofile.PreparedProfile, meta *taskmeta.MetaRecord) {
				meta.RuntimePreflightSHA256 = ""
			},
		},
		{
			name: "different marker",
			mutate: func(profile *providerprofile.PreparedProfile, _ *taskmeta.MetaRecord) {
				profile.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-capability"))
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			current := providerprofile.Clone(profile)
			currentMeta := meta
			testCase.mutate(&current, &currentMeta)
			if err := current.MatchesPendingRuntimeRefresh(fixture.Request, currentMeta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("invalid pending marker error=%v, want identity mismatch", err)
			}
		})
	}
}

func pendingRuntimeRefreshProfile(fixture deferredfixture.Fixture) providerprofile.PreparedProfile {
	refreshed := providerprofile.Clone(fixture.Pending)
	refreshed.Plan.RuntimePreflightSHA256 = fixture.Capability
	refreshed.Plan.Executable = "/opt/provider-v2"
	refreshed.Plan.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("provider-v2"))
	refreshed.Effective.Digest = taskdigest.ComputeSHA256([]byte("effective-policy-v2"))
	refreshed.Effective.Policy.RuntimeSHA256 = taskdigest.ComputeSHA256([]byte("provider-runtime-v2"))
	return refreshed
}
