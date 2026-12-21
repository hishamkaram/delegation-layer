package pi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	piargs "github.com/hishamkaram/delegation-layer/internal/provider/pi/arguments"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	piruntime "github.com/hishamkaram/delegation-layer/internal/provider/pi/runtime"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestProfileReconstructionRetainsNativeAndLegacyBindings(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run("native/"+mode, func(t *testing.T) {
			testNativeProfileReconstruction(t, mode)
		})
	}
	t.Run("legacy", testLegacyProfileReconstruction)
}

func TestNativeReadOnlyProfilePinsSettingsSessionDirectory(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	cliDir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(cliDir, "pi"), []byte("pi fixture"), 0o700); writeErr != nil {
		t.Fatal(writeErr)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", cliDir)
	request := pifixture.Request(picontract.ModeReadOnly)
	request.CanonicalCwd = workspace
	firstSession, err := config.CanonicalizePath(filepath.Join(home, ".pi", "agent", "sessions", "first"))
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), []byte(`{"sessionDir":"`+firstSession+`"}`), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	first := finalizeProfile(t, mustPrepareCandidate(t, request), time.Now())
	if !slices.Contains(first.Plan.Environment, pienv.SessionDirEnv+"="+firstSession) {
		t.Fatalf("resolved session directory was not pinned: %q", first.Plan.Environment)
	}

	secondSession := filepath.Join(home, ".pi", "agent", "sessions", "second")
	if writeErr := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), []byte(`{"sessionDir":"`+secondSession+`"}`), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	replayCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		EffectiveConfig:     first.Effective,
		Environment:         first.Plan.Environment,
		EnvironmentRecorded: true,
		Predicate:           first.Plan.Predicate,
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	replay := finalizeProfile(t, replayCandidate, time.Now())
	if !slices.Contains(replay.Plan.Environment, pienv.SessionDirEnv+"="+firstSession) || slices.Contains(replay.Plan.Environment, pienv.SessionDirEnv+"="+secondSession) {
		t.Fatalf("replay did not retain admitted session directory: %q", replay.Plan.Environment)
	}
	if !slices.Equal(replay.Plan.Environment, first.Plan.Environment) || !slices.Equal(replay.Plan.Arguments, first.Plan.Arguments) || !effectivepolicy.CompareEffectiveConfigs(replay.Effective, first.Effective) {
		t.Fatalf("replay changed the admitted launch contract: environment=%q/%q arguments=%q/%q policy=%+v/%+v", replay.Plan.Environment, first.Plan.Environment, replay.Plan.Arguments, first.Plan.Arguments, *replay.Effective.Policy, *first.Effective.Policy)
	}
}

func testNativeProfileReconstruction(t *testing.T, mode string) {
	t.Helper()
	request, now := profileReconstructionFixture(t, mode)
	nativeProfile := finalizeProfile(t, mustPrepareCandidate(t, request), now)
	requireNativeProfile(t, nativeProfile, mode)

	nativeReplayCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{EffectiveConfig: nativeProfile.Effective}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	nativeReplay := finalizeProfile(t, nativeReplayCandidate, now)
	if !effectivepolicy.CompareEffectiveConfigs(nativeProfile.Effective, nativeReplay.Effective) {
		t.Fatalf("native reconstruction changed effective config: replay=%+v", nativeReplay.Effective)
	}
	if !slices.Equal(nativeProfile.Plan.Arguments, nativeReplay.Plan.Arguments) || !nativeProfile.Plan.Predicate.Equal(nativeReplay.Plan.Predicate) {
		t.Fatalf("native reconstruction changed launch binding: args=%q/%q predicate=%+v/%+v", nativeProfile.Plan.Arguments, nativeReplay.Plan.Arguments, nativeProfile.Plan.Predicate, nativeReplay.Plan.Predicate)
	}
	if mode == picontract.ModeReadOnly {
		historicalCandidate, historicalErr := PrepareExistingCandidate(request, taskmeta.MetaRecord{
			EffectiveConfig: nativeProfile.Effective,
			Predicate:       picontract.ReadOnlyV2Reference(),
		}, os.Environ())
		if historicalErr != nil {
			t.Fatal(historicalErr)
		}
		historicalProfile := finalizeProfile(t, historicalCandidate, now)
		if !historicalProfile.Plan.Predicate.Equal(picontract.ReadOnlyV2Reference()) {
			t.Fatalf("native read-only v2 reconstruction changed predicate=%+v", historicalProfile.Plan.Predicate)
		}
	}
	historical := picontract.ReadOnlyV3Reference()
	if mode == picontract.ModeWorkspaceWrite {
		historical = picontract.WorkspaceWriteV3Reference()
	}
	historicalCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		EffectiveConfig: nativeProfile.Effective,
		Predicate:       historical,
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	historicalProfile := finalizeProfile(t, historicalCandidate, now)
	historicalArguments, err := piargs.JsonArgumentsForProfile(request, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !historicalProfile.Plan.Predicate.Equal(historical) || !slices.Equal(historicalProfile.Plan.Arguments, historicalArguments) {
		t.Fatalf("native %s v3 reconstruction changed launch binding: args=%q predicate=%+v", mode, historicalProfile.Plan.Arguments, historicalProfile.Plan.Predicate)
	}
}

func testLegacyProfileReconstruction(t *testing.T) {
	t.Helper()
	request, now := profileReconstructionFixture(t, picontract.ModeReadOnly)
	legacyCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{EffectiveConfig: effectivepolicy.EffectiveConfig{
		Policy: &effectivepolicy.PolicyDetails{ProfileRevision: picontract.ProfileRevision},
	}}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	requireLegacyInspection(t, legacyCandidate)

	legacyProfile := finalizeProfile(t, legacyCandidate, now)
	legacyArguments, err := piargs.LegacyJSONArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	legacyEnvironment, err := pienv.Prepare(os.Environ(), false)
	if err != nil {
		t.Fatal(err)
	}
	legacyArguments = append(legacyArguments, "--session-dir", legacyEnvironment.SessionDir)
	if !slices.Equal(legacyProfile.Plan.Arguments, legacyArguments) || !legacyProfile.Plan.Predicate.Equal(picontract.LegacyReference()) {
		t.Fatalf("legacy launch reconstruction args=%q predicate=%+v", legacyProfile.Plan.Arguments, legacyProfile.Plan.Predicate)
	}
}

func TestProfileReconstructionPreservesPreUpgradePredicate(t *testing.T) {
	for _, reference := range []predicateref.PredicateRef{picontract.ReadOnlyV5Reference(), picontract.ReadOnlyV4Reference(), picontract.WorkspaceWriteV7Reference(), picontract.WorkspaceWriteV5Reference(), picontract.WorkspaceWriteV4Reference()} {
		t.Run(reference.Mode, func(t *testing.T) {
			request, now := profileReconstructionFixture(t, reference.Mode)
			current := finalizeProfile(t, mustPrepareCandidate(t, request), now)
			candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: reference, EffectiveConfig: current.Effective}, os.Environ())
			if err != nil {
				t.Fatal(err)
			}
			rebuilt := finalizeProfile(t, candidate, now)
			historicalArguments, err := piargs.JsonArgumentsForProfile(request, true, false)
			if err != nil {
				t.Fatal(err)
			}
			if !rebuilt.Plan.Predicate.Equal(reference) || !slices.Equal(rebuilt.Plan.Arguments, historicalArguments) || !effectivepolicy.CompareEffectiveConfigs(rebuilt.Effective, current.Effective) {
				t.Fatalf("existing task contract changed: %+v", rebuilt)
			}
		})
	}
}

func TestWorkspaceWriteV7ReconstructionRetainsRuntimeCapability(t *testing.T) {
	request, now := profileReconstructionFixture(t, picontract.ModeWorkspaceWrite)
	current := finalizeProfile(t, mustPrepareCandidate(t, request), now)
	candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		Predicate:       picontract.WorkspaceWriteV7Reference(),
		EffectiveConfig: current.Effective,
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil {
		t.Fatalf("workspace-write v7 inspection=%+v", candidate.Inspection)
	}
	wantFlags := []string{"--mode", "--model", "--thinking", "--session"}
	if !slices.Equal(candidate.Inspection.Runtime.RequiredFlags, wantFlags) || slices.Contains(candidate.Inspection.Runtime.RequiredFlags, "--tools") {
		t.Fatalf("workspace-write v7 requirements=%q", candidate.Inspection.Runtime.RequiredFlags)
	}
	rebuilt := finalizeProfile(t, candidate, now)
	if !rebuilt.Plan.Predicate.Equal(picontract.WorkspaceWriteV7Reference()) || slices.Contains(rebuilt.Plan.Arguments, "--tools") {
		t.Fatalf("workspace-write v7 reconstruction changed launch contract: %+v", rebuilt.Plan)
	}
}

func TestCurrentNativeProfileAdmitsWithoutRuntimeFacts(t *testing.T) {
	request, now := profileReconstructionFixture(t, picontract.ModeReadOnly)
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

	finalized := finalizeProfile(t, candidate, now)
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
	request, _ := profileReconstructionFixture(t, picontract.ModeReadOnly)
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

func TestHistoricalProfilesRemainFinalizerOnly(t *testing.T) {
	request, now := profileReconstructionFixture(t, picontract.ModeReadOnly)
	current := finalizeProfile(t, mustPrepareCandidate(t, request), now)
	candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		EffectiveConfig: current.Effective,
		Predicate:       picontract.ReadOnlyV5Reference(),
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Admit != nil {
		t.Fatal("historical native profile exposed static admission")
	}
	if _, err = candidate.Finalize(nil, now); err == nil {
		t.Fatal("finalizer accepted missing runtime facts")
	}
}

func TestWorkspaceHistoricalRuntimeRequirementsMatchReconstructedArguments(t *testing.T) {
	request, now := profileReconstructionFixture(t, picontract.ModeWorkspaceWrite)
	currentCandidate := mustPrepareCandidate(t, request)
	current := finalizeProfile(t, currentCandidate, now)
	currentFlags := []string{"--mode", "--tools", "--model", "--thinking", "--session"}
	currentDigest := requireRuntimeProbeDefinition(t, currentCandidate.Inspection, currentFlags)
	cases := []struct {
		name                   string
		reference              predicateref.PredicateRef
		wantFlags              []string
		wantToolsFlag          bool
		wantCurrentProbeDigest bool
	}{
		{
			name:                   "v3",
			reference:              picontract.WorkspaceWriteV3Reference(),
			wantFlags:              currentFlags,
			wantToolsFlag:          false,
			wantCurrentProbeDigest: true,
		},
		{
			name:                   "v4",
			reference:              picontract.WorkspaceWriteV4Reference(),
			wantFlags:              currentFlags,
			wantToolsFlag:          false,
			wantCurrentProbeDigest: true,
		},
		{
			name:                   "v5",
			reference:              picontract.WorkspaceWriteV5Reference(),
			wantFlags:              currentFlags,
			wantToolsFlag:          false,
			wantCurrentProbeDigest: true,
		},
		{
			name:          "v7",
			reference:     picontract.WorkspaceWriteV7Reference(),
			wantFlags:     []string{"--mode", "--model", "--thinking", "--session"},
			wantToolsFlag: false,
		},
		{
			name:                   "current",
			reference:              picontract.ReferenceForMode(picontract.ModeWorkspaceWrite),
			wantFlags:              currentFlags,
			wantToolsFlag:          true,
			wantCurrentProbeDigest: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
				EffectiveConfig: current.Effective,
				Predicate:       testCase.reference,
			}, os.Environ())
			if err != nil {
				t.Fatal(err)
			}
			gotDigest := requireRuntimeProbeDefinition(t, candidate.Inspection, testCase.wantFlags)
			if (gotDigest == currentDigest) != testCase.wantCurrentProbeDigest {
				t.Fatalf("runtime definition digest=%s matches current=%t want match=%t", gotDigest, gotDigest == currentDigest, testCase.wantCurrentProbeDigest)
			}

			rebuilt := finalizeProfile(t, candidate, now)
			if !rebuilt.Plan.Predicate.Equal(testCase.reference) {
				t.Fatalf("reconstructed predicate=%+v want=%+v", rebuilt.Plan.Predicate, testCase.reference)
			}
			if got := slices.Contains(rebuilt.Plan.Arguments, "--tools"); got != testCase.wantToolsFlag {
				t.Fatalf("reconstructed argv=%q contains --tools=%t want=%t", rebuilt.Plan.Arguments, got, testCase.wantToolsFlag)
			}
		})
	}
}

func profileReconstructionFixture(t *testing.T, mode string) (taskspec.TaskRecord, time.Time) {
	t.Helper()
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	cliDir := t.TempDir()
	cliPath := filepath.Join(cliDir, "pi")
	if err := os.WriteFile(cliPath, []byte("pi fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", cliDir)
	request := pifixture.Request(mode)
	request.CanonicalCwd = workspace
	return request, time.Now()
}

func mustPrepareCandidate(t *testing.T, request taskspec.TaskRecord) providercandidate.ProfileCandidate {
	t.Helper()
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	return candidate
}

func finalizeProfile(t *testing.T, candidate providercandidate.ProfileCandidate, now time.Time) providerprofile.PreparedProfile {
	t.Helper()
	if candidate.Inspection == nil {
		t.Fatal("profile candidate has no runtime inspection")
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, now)
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func requireNativeProfile(t *testing.T, profile providerprofile.PreparedProfile, mode string) {
	t.Helper()
	policy := profile.Effective.Policy
	if policy == nil || policy.ProfileRevision != providernative.NativeProfileRevision || len(policy.Sources) != 0 {
		t.Fatalf("native effective policy=%+v", policy)
	}
	if profile.Effective.Containment != mode {
		t.Fatalf("native containment=%q want=%q", profile.Effective.Containment, mode)
	}
	wantApproval := "read-only"
	if mode == picontract.ModeWorkspaceWrite {
		wantApproval = "provider-native"
	}
	if profile.Effective.Approval != wantApproval {
		t.Fatalf("native approval=%q want=%q", profile.Effective.Approval, wantApproval)
	}
	if !profile.Plan.Predicate.Equal(picontract.ReferenceForMode(mode)) {
		t.Fatalf("native predicate=%+v", profile.Plan.Predicate)
	}
}

func requireLegacyInspection(t *testing.T, candidate providercandidate.ProfileCandidate) {
	t.Helper()
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil {
		t.Fatalf("legacy inspection=%+v", candidate.Inspection)
	}
	legacyRequirements := piruntime.LegacyRuntimeRequirements()
	if !slices.Equal(candidate.Inspection.Runtime.RequiredFlags, legacyRequirements.RequiredFlags) {
		t.Fatalf("legacy inspection requirements=%+v", candidate.Inspection)
	}
}
