package provider

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/deferredfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestCatalogDeferredAdmissionDerivesPlanDigestAndKeepsFinalizerStrict(t *testing.T) {
	fixture := deferredfixture.New(t)
	registration := testRegistration(fixture.Request.Provider, fixture.Request.Mode)
	registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(fixture.Pending, fixture.Pending), nil
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := catalog.Candidate(fixture.Request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	if _, finalizeErr := candidate.Finalize(nil, time.Unix(2_000_000_000, 0)); finalizeErr == nil {
		t.Fatal("strict catalog finalizer invented an observed runtime")
	}
	profile, err := candidate.Admit()
	if err != nil {
		t.Fatalf("valid static admission was rejected: %v", err)
	}
	if profile.RuntimePreflightSHA256 != fixture.Capability || profile.Plan.RuntimePreflightSHA256 != fixture.Capability {
		t.Fatalf("runtime preflight digest was not derived into the plan: profile=%+v want=%s", profile, fixture.Capability)
	}
	if profile.ObservedVersion != "" || profile.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) {
		t.Fatalf("static admission invented runtime observation: %+v", profile)
	}
	if err := profile.ValidateAdmission(fixture.Request); err != nil {
		t.Fatalf("catalog returned an invalid pending profile: %v", err)
	}
}

func TestCatalogFinalizerRejectsWrongRuntimeLaunchIdentityWithoutAuthority(t *testing.T) {
	fixture := deferredfixture.New(t)
	cases := []struct {
		name   string
		mutate func(*providerprofile.PreparedProfile)
	}{
		{
			name: "executable",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Executable = "/opt/other-provider"
			},
		},
		{
			name: "executable digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("other-provider"))
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			finalized := providerprofile.Clone(fixture.Finalized)
			testCase.mutate(&finalized)
			registration := testRegistration(fixture.Request.Provider, fixture.Request.Mode)
			registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				return fixture.Candidate(fixture.Pending, finalized), nil
			}
			catalog, err := NewCatalog(registration)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := catalog.Candidate(fixture.Request, profilefixture.Environment())
			if err != nil {
				t.Fatal(err)
			}
			profile, err := candidate.Finalize(nil, time.Unix(2_000_000_000, 0))
			if !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("wrong finalized runtime launch identity error=%v, want identity mismatch", err)
			}
			if !reflect.DeepEqual(profile, providerprofile.PreparedProfile{}) {
				t.Fatalf("rejected finalized profile retained authority: %+v", profile)
			}
		})
	}
}

func TestCatalogDeferredAdmissionBindsRuntimeAndPredicateContracts(t *testing.T) {
	fixture := deferredfixture.New(t)
	cases := []struct {
		name    string
		mutate  func(*providerprofile.PreparedProfile)
		wantErr error
	}{
		{
			name: "capability digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-capability"))
			},
			wantErr: taskfault.ErrIdentityMismatch,
		},
		{
			name: "directory",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Directory = "/other-workspace"
			},
			wantErr: taskfault.ErrIdentityMismatch,
		},
		{
			name: "writable roots",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.WritableRoots = []string{"/other-runtime"}
			},
			wantErr: taskfault.ErrIdentityMismatch,
		},
		{
			name: "registered predicate",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Predicate = predicateref.PredicateRef{Adapter: fixture.Request.Provider, Mode: fixture.Request.Mode, Version: "unknown", SHA256: taskdigest.ComputeSHA256([]byte("unknown-predicate"))}
			},
			wantErr: providercontract.ErrProfileUnavailable,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			registration := testRegistration(fixture.Request.Provider, fixture.Request.Mode)
			admit := providerprofile.Clone(fixture.Pending)
			testCase.mutate(&admit)
			registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				return fixture.Candidate(admit, fixture.Pending), nil
			}
			catalog, err := NewCatalog(registration)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := catalog.Candidate(fixture.Request, profilefixture.Environment())
			if err != nil {
				t.Fatal(err)
			}
			_, err = candidate.Admit()
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("admission error=%v, want %v", err, testCase.wantErr)
			}
		})
	}

	registration := testRegistration(fixture.Request.Provider, fixture.Request.Mode)
	registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		candidate := fixture.Candidate(fixture.Pending, fixture.Pending)
		mixed := fixture.Definition
		mixed.Arguments = []string{"--native"}
		mixed.Project = func([]byte) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }
		candidate.Inspection = &mixed
		return candidate, nil
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Candidate(fixture.Request, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("non-runtime admission candidate was accepted: %v", err)
	}
}

func TestCatalogDeferredAdmissionNormalizesAndDeeplyIsolatesProfiles(t *testing.T) {
	fixture := deferredfixture.New(t)
	pending := providerprofile.Clone(fixture.Pending)
	pending.Plan.Arguments = append(pending.Plan.Arguments, "")
	pending.Plan.InputFiles = []launchfiles.InputFile{
		{Name: "settings.json", ArgumentIndex: 1, Content: `{"mode":"read-only"}`},
		{Name: "a.json", ArgumentIndex: 3, Content: "a"},
	}
	pending.Plan.OutputArtifacts = []launchfiles.OutputArtifact{
		{Name: "z-output", ArgumentIndex: 7},
		{Name: "answer.txt", ArgumentIndex: 5},
	}
	finalized := providerprofile.Clone(fixture.Finalized)
	finalized.Plan.Arguments = slices.Clone(pending.Plan.Arguments)
	finalized.Plan.InputFiles = slices.Clone(pending.Plan.InputFiles)
	finalized.Plan.OutputArtifacts = slices.Clone(pending.Plan.OutputArtifacts)
	before, err := json.Marshal([]any{pending.Plan, pending.Effective, pending.WritableRoots, finalized.Plan, finalized.Effective, finalized.WritableRoots})
	if err != nil {
		t.Fatal(err)
	}

	candidate := requireCatalogDeferredCandidate(t, fixture, pending, finalized)
	admitted, err := candidate.Admit()
	if err != nil {
		t.Fatalf("static admission was rejected: %v", err)
	}
	prepared, err := candidate.Finalize(nil, time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatalf("normal finalizer was rejected: %v", err)
	}
	wantInputs := []launchfiles.InputFile{
		{Name: "a.json", ArgumentIndex: 3, Content: "a"},
		{Name: "settings.json", ArgumentIndex: 1, Content: `{"mode":"read-only"}`},
	}
	wantOutputs := []launchfiles.OutputArtifact{
		{Name: "answer.txt", ArgumentIndex: 5},
		{Name: "z-output", ArgumentIndex: 7},
	}
	assertDeferredArtifactNormalization(t, admitted, prepared, wantInputs, wantOutputs)

	mutateDeferredAdmissionResult(&admitted)
	second, err := candidate.Admit()
	if err != nil {
		t.Fatalf("second static admission was rejected: %v", err)
	}
	assertDeferredAdmissionIsolation(t, second)
	after, err := json.Marshal([]any{pending.Plan, pending.Effective, pending.WritableRoots, finalized.Plan, finalized.Effective, finalized.WritableRoots})
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("catalog normalization or a returned profile mutated factory storage")
	}
}

func requireCatalogDeferredCandidate(t *testing.T, fixture deferredfixture.Fixture, admitProfile, finalizeProfile providerprofile.PreparedProfile) providercandidate.ProfileCandidate {
	t.Helper()
	registration := testRegistration(fixture.Request.Provider, fixture.Request.Mode)
	registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		// Return the factory's shared backing data. The catalog owns isolation;
		// a cloning fake would conceal a missing clone at that boundary.
		return providercandidate.ProfileCandidate{
			Directory: fixture.Request.CanonicalCwd, WritableRoots: fixture.Roots, Inspection: &fixture.Definition,
			Admit:    func() (providerprofile.PreparedProfile, error) { return admitProfile, nil },
			Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) { return finalizeProfile, nil },
		}, nil
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := catalog.Candidate(fixture.Request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	return candidate
}

func assertDeferredArtifactNormalization(t *testing.T, admitted, finalized providerprofile.PreparedProfile, wantInputs []launchfiles.InputFile, wantOutputs []launchfiles.OutputArtifact) {
	t.Helper()
	if !reflect.DeepEqual(admitted.Plan.InputFiles, wantInputs) || !reflect.DeepEqual(finalized.Plan.InputFiles, wantInputs) {
		t.Fatalf("common input normalization mismatch: admitted=%+v finalized=%+v", admitted.Plan.InputFiles, finalized.Plan.InputFiles)
	}
	if !reflect.DeepEqual(admitted.Plan.OutputArtifacts, wantOutputs) || !reflect.DeepEqual(finalized.Plan.OutputArtifacts, wantOutputs) {
		t.Fatalf("common output normalization mismatch: admitted=%+v finalized=%+v", admitted.Plan.OutputArtifacts, finalized.Plan.OutputArtifacts)
	}
}

func mutateDeferredAdmissionResult(profile *providerprofile.PreparedProfile) {
	profile.Plan.Arguments[1] = "mutated"
	profile.Plan.Environment[0] = "LANG=mutated"
	profile.Plan.InputFiles[0].Content = "mutated"
	profile.Plan.OutputArtifacts[0].Name = "mutated"
	profile.WritableRoots[0] = "/mutated-runtime"
	profile.Effective.Policy.WritableRoots[0] = "/mutated-runtime"
}

func assertDeferredAdmissionIsolation(t *testing.T, profile providerprofile.PreparedProfile) {
	t.Helper()
	if profile.Plan.Arguments[1] != "" || profile.Plan.Environment[0] != "LANG=C" || profile.Plan.InputFiles[0].Content != "a" || profile.Plan.OutputArtifacts[0].Name != "answer.txt" || profile.WritableRoots[0] != "/runtime" || profile.Effective.Policy.WritableRoots[0] != "/runtime" {
		t.Fatalf("admission result was not deeply isolated: %+v", profile)
	}
}
