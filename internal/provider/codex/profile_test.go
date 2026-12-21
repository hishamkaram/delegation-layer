package codex

import (
	"os"
	"slices"
	"testing"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	cxargs "github.com/hishamkaram/delegation-layer/internal/provider/codex/arguments"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	cxruntime "github.com/hishamkaram/delegation-layer/internal/provider/codex/runtime"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestProfileReconstructionRetainsNativeAndLegacyBindings(t *testing.T) {
	t.Run("native", testNativeProfileReconstruction)
	t.Run("pre-native-runtime-reported", func(t *testing.T) {
		t.Helper()
		testHistoricalProfileReconstruction(t, cxcontract.Reference())
	})
	t.Run("legacy", func(t *testing.T) {
		t.Helper()
		testHistoricalProfileReconstruction(t, cxcontract.LegacyReference())
	})
}

func TestCurrentNativeProfileAdmitsWithoutRuntimeFacts(t *testing.T) {
	request, now := cxprofile.Reconstruction(t)
	candidate := mustPrepareCandidate(t, request)
	if candidate.Admit == nil {
		t.Fatal("current native candidate does not expose static admission")
	}
	static, err := candidate.Admit()
	if err != nil {
		t.Fatal(err)
	}
	if static.ObservedVersion != "" || static.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) {
		t.Fatalf("static admission claimed runtime facts: version=%q runtime=%+v", static.ObservedVersion, static.Plan.ProviderRuntime)
	}
	err = taskdigest.ValidateSHA256(static.RuntimePreflightSHA256)
	if err != nil {
		t.Fatalf("static capability digest=%q: %v", static.RuntimePreflightSHA256, err)
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(*candidate.Inspection)
	if err != nil || static.RuntimePreflightSHA256 != capability {
		t.Fatalf("static capability digest=%q want=%q err=%v", static.RuntimePreflightSHA256, capability, err)
	}
	if static.Plan.RuntimePreflightSHA256 != "" {
		t.Fatalf("provider static admission populated plan marker=%q", static.Plan.RuntimePreflightSHA256)
	}
	if _, err = candidate.Finalize(nil, now); err == nil {
		t.Fatal("finalizer accepted missing runtime facts")
	}

	finalized := cxprofile.Finalize(t, candidate, now)
	// Path-only runtime facts finalize without inventing a version.
	if finalized.RuntimePreflightSHA256 != "" || finalized.ObservedVersion != "" {
		t.Fatalf("finalized profile retained pending runtime state or invented a version: %+v", finalized)
	}
	if !slices.Equal(static.Plan.Arguments, finalized.Plan.Arguments) ||
		!slices.Equal(static.Plan.Environment, finalized.Plan.Environment) ||
		!effectivepolicy.CompareEffectiveConfigs(static.Effective, finalized.Effective) {
		t.Fatalf("static and finalized launch contracts differ: static=%+v finalized=%+v", static, finalized)
	}
}

func TestPendingCurrentNativeProfileReconstructsStaticAdmission(t *testing.T) {
	request, _ := cxprofile.Reconstruction(t)
	candidate := mustPrepareCandidate(t, request)
	admitted, err := candidate.Admit()
	if err != nil {
		t.Fatal(err)
	}
	pending, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		EffectiveConfig:        admitted.Effective,
		RuntimePreflightSHA256: admitted.RuntimePreflightSHA256,
		Environment:            slices.Clone(admitted.Plan.Environment),
		EnvironmentRecorded:    true,
		Predicate:              admitted.Plan.Predicate,
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if pending.Admit == nil {
		t.Fatal("pending current native profile lost static admission")
	}
	rebuilt, err := pending.Admit()
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt.ObservedVersion != "" || rebuilt.RuntimePreflightSHA256 != admitted.RuntimePreflightSHA256 {
		t.Fatalf("pending reconstruction claimed unexpected runtime state: rebuilt=%+v admitted=%+v", rebuilt, admitted)
	}
	if !slices.Equal(rebuilt.Plan.Arguments, admitted.Plan.Arguments) ||
		!slices.Equal(rebuilt.Plan.Environment, admitted.Plan.Environment) ||
		!effectivepolicy.CompareEffectiveConfigs(rebuilt.Effective, admitted.Effective) {
		t.Fatalf("pending reconstruction changed static launch contract: rebuilt=%+v admitted=%+v", rebuilt, admitted)
	}
}

func testNativeProfileReconstruction(t *testing.T) {
	t.Helper()
	request, now := cxprofile.Reconstruction(t)
	nativeProfile := cxprofile.Finalize(t, mustPrepareCandidate(t, request), now)
	requireNativeProfile(t, nativeProfile)

	nativeMeta := cxprofile.Meta(nativeProfile)
	nativeReplayCandidate, err := PrepareExistingCandidate(request, nativeMeta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	nativeReplay := cxprofile.Finalize(t, nativeReplayCandidate, now)
	if !effectivepolicy.CompareEffectiveConfigs(nativeProfile.Effective, nativeReplay.Effective) {
		t.Fatalf("native reconstruction changed effective config: replay=%+v", nativeReplay.Effective)
	}
	if err := nativeReplay.Matches(request, nativeMeta); err != nil {
		t.Fatalf("native metadata no longer matches: %v", err)
	}
}

func testHistoricalProfileReconstruction(t *testing.T, storedPredicate predicateref.PredicateRef) {
	t.Helper()
	request, now := cxprofile.Reconstruction(t)
	legacyCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{EffectiveConfig: effectivepolicy.EffectiveConfig{
		Policy: &effectivepolicy.PolicyDetails{ProfileRevision: cxcontract.ProfileRevision},
	}, Predicate: storedPredicate}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	requireLegacyInspection(t, legacyCandidate)

	legacyArguments, output, err := cxargs.LegacyExecArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	legacyProfile := cxprofile.Finalize(t, legacyCandidate, now)
	if !slices.Equal(legacyProfile.Plan.Arguments, legacyArguments) || legacyProfile.Plan.OutputArtifacts[0].ArgumentIndex != output || !legacyProfile.Plan.Predicate.Equal(storedPredicate) {
		t.Fatalf("legacy launch reconstruction args=%q output=%+v predicate=%+v", legacyProfile.Plan.Arguments, legacyProfile.Plan.OutputArtifacts, legacyProfile.Plan.Predicate)
	}
	if err := legacyProfile.Matches(request, cxprofile.Meta(legacyProfile)); err != nil {
		t.Fatalf("historical metadata no longer matches: %v", err)
	}
}

func mustPrepareCandidate(t *testing.T, request taskspec.TaskRecord) providercandidate.ProfileCandidate {
	t.Helper()
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	return candidate
}

func requireNativeProfile(t *testing.T, profile providerprofile.PreparedProfile) {
	t.Helper()
	policy := profile.Effective.Policy
	if policy == nil || policy.ProfileRevision != providernative.NativeProfileRevision || len(policy.Sources) != 0 {
		t.Fatalf("native effective policy=%+v", policy)
	}
	if !profile.Plan.Predicate.Equal(cxcontract.Reference()) {
		t.Fatalf("native predicate=%+v", profile.Plan.Predicate)
	}
}

func requireLegacyInspection(t *testing.T, candidate providercandidate.ProfileCandidate) {
	t.Helper()
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil {
		t.Fatalf("legacy inspection=%+v", candidate.Inspection)
	}
	legacyRequirements := cxruntime.LegacyRuntimeRequirements()
	if !slices.Equal(candidate.Inspection.Runtime.RequiredFlags, legacyRequirements.RequiredFlags) {
		t.Fatalf("legacy inspection requirements=%+v", candidate.Inspection)
	}
}
