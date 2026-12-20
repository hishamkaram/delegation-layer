package profile_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/internal/deferredfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
)

func TestPreparedProfileDeferredAdmissionRejectsInventedObservation(t *testing.T) {
	fixture := deferredfixture.New(t)
	if fixture.Pending.ObservedVersion != "" || fixture.Pending.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) {
		t.Fatalf("pending profile invented runtime observation: %+v", fixture.Pending)
	}
	if err := fixture.Pending.ValidateAdmission(fixture.Request); err != nil {
		t.Fatalf("valid pending profile was rejected: %v", err)
	}
	withPlanMarker := providerprofile.Clone(fixture.Pending)
	withPlanMarker.Plan.RuntimePreflightSHA256 = fixture.Capability
	if err := withPlanMarker.ValidateAdmission(fixture.Request); err != nil {
		t.Fatalf("pending profile with the derived plan digest was rejected: %v", err)
	}
	if err := fixture.Pending.Validate(fixture.Request); err == nil {
		t.Fatal("strict validation accepted a profile without observed runtime facts")
	}

	cases := []struct {
		name   string
		mutate func(*providerprofile.PreparedProfile)
	}{
		{
			name: "invalid preflight digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.RuntimePreflightSHA256 = "invalid"
			},
		},
		{
			name: "missing preflight digest with pending plan marker",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.RuntimePreflightSHA256 = profile.RuntimePreflightSHA256
				profile.RuntimePreflightSHA256 = ""
			},
		},
		{
			name: "observed version",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.ObservedVersion = "provider-v1"
			},
		},
		{
			name: "provider runtime observation",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{Executable: "/bin/provider", Version: "provider-v1", SHA256: profile.Plan.ExecutableSHA256}
			},
		},
		{
			name: "relative executable",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Executable = "provider"
			},
		},
		{
			name: "invalid executable digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.ExecutableSHA256 = "invalid"
			},
		},
		{
			name: "ambient environment",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Environment = nil
			},
		},
		{
			name: "mismatched plan digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-capability"))
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			profile := providerprofile.Clone(fixture.Pending)
			testCase.mutate(&profile)
			if err := profile.ValidateAdmission(fixture.Request); err == nil {
				t.Fatal("invalid pending profile was accepted")
			}
		})
	}
}

// TestFinalizedProfileAcceptsPathOnlyObservation proves the observed version
// and digest are optional: a completed preflight that observed only the
// installed path validates, while a malformed present digest still refuses.
func TestFinalizedProfileAcceptsPathOnlyObservation(t *testing.T) {
	fixture := deferredfixture.New(t)
	profile := providerprofile.Clone(fixture.Finalized)
	profile.ObservedVersion = ""
	profile.Plan.ExecutableSHA256 = ""
	profile.Plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{Executable: profile.Plan.Executable}
	if err := profile.Validate(fixture.Request); err != nil {
		t.Fatalf("path-only finalized profile was refused: %v", err)
	}
	pending := providerprofile.Clone(fixture.Pending)
	pending.Plan.ExecutableSHA256 = ""
	if err := pending.ValidateAdmission(fixture.Request); err != nil {
		t.Fatalf("pending profile without a provider digest was refused: %v", err)
	}
	pending.Plan.ExecutableSHA256 = "invalid"
	if err := pending.ValidateAdmission(fixture.Request); err == nil {
		t.Fatal("malformed present provider digest was accepted")
	}
}
