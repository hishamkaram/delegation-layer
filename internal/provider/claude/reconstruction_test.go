package claude

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestExistingProfilePreservesPreUpgradePredicates(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for _, reference := range []predicateref.PredicateRef{
			clcontract.HistoricalNativeReferenceForMode(mode),
			clcontract.PreviousNativeProbeReferenceForMode(mode),
		} {
			t.Run(mode+"/"+reference.Version, func(t *testing.T) {
				testPreUpgradeProfile(t, mode, false, reference)
			})
		}
		for _, reference := range []predicateref.PredicateRef{
			clcontract.HistoricalInteractionReference(mode),
			clcontract.PreviousInteractionReference(mode),
		} {
			t.Run(mode+"/interactive/"+reference.Version, func(t *testing.T) {
				testPreUpgradeProfile(t, mode, true, reference)
			})
		}
	}
}

func TestCurrentNativeProfileAdmitsWithoutRuntimeFacts(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "claude"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	request := clrequestfixture.Request()
	request.CanonicalCwd = directory
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	static := requireStaticAdmission(t, candidate)
	assertFinalizedAdmission(t, candidate, static)
}

func requireStaticAdmission(t *testing.T, candidate providercandidate.ProfileCandidate) providerprofile.PreparedProfile {
	t.Helper()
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
	if candidate.Inspection == nil {
		t.Fatal("current native candidate omitted runtime inspection")
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(*candidate.Inspection)
	if err != nil {
		t.Fatal(err)
	}
	if static.RuntimePreflightSHA256 != capability {
		t.Fatalf("static capability digest=%q want=%q", static.RuntimePreflightSHA256, capability)
	}
	if static.Plan.RuntimePreflightSHA256 != "" {
		t.Fatalf("provider static admission populated plan marker=%q", static.Plan.RuntimePreflightSHA256)
	}
	return static
}

func assertFinalizedAdmission(t *testing.T, candidate providercandidate.ProfileCandidate, static providerprofile.PreparedProfile) {
	t.Helper()
	if _, err := candidate.Finalize(nil, time.Now()); err == nil {
		t.Fatal("finalizer accepted missing runtime facts")
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable, Version: "Claude fixture", SHA256: candidate.Inspection.ExecutableSHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	finalized, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if finalized.RuntimePreflightSHA256 != "" || finalized.ObservedVersion == "" {
		t.Fatalf("finalized profile retained pending runtime state: %+v", finalized)
	}
	if !slices.Equal(static.Plan.Arguments, finalized.Plan.Arguments) ||
		!slices.Equal(static.Plan.Environment, finalized.Plan.Environment) ||
		!effectivepolicy.CompareEffectiveConfigs(static.Effective, finalized.Effective) {
		t.Fatalf("static and finalized launch contracts differ: static=%+v finalized=%+v", static, finalized)
	}
}

func TestPendingCurrentNativeProfileReconstructsStaticAdmission(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "claude"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	request := clrequestfixture.Request()
	request.CanonicalCwd = directory
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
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

func testPreUpgradeProfile(t *testing.T, mode string, interactive bool, reference predicateref.PredicateRef) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "claude"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	request := clrequestfixture.Request()
	request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
	request.RequestedConfig.Interactive = interactive
	request.RequestedConfig.Model = "claude-sonnet-4"
	request.RequestedConfig.Effort = "max"
	freshCandidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: freshCandidate.Inspection.Executable, SHA256: freshCandidate.Inspection.ExecutableSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := freshCandidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	meta := taskmeta.MetaRecord{Predicate: reference, EffectiveConfig: current.Effective, Environment: current.Plan.Environment, EnvironmentRecorded: true}
	existing, err := PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	wantFlags := []string{
		"--print", "--input-format", "--output-format", "--verbose", "--permission-mode",
		"--permission-prompts", "--resume", "--session-id", "--model", "--effort",
	}
	historicalDefinitionDigest := clprofilefixture.RequireRuntimeProbeDefinition(t, existing.Inspection, wantFlags)
	freshDefinitionDigest := clprofilefixture.RequireRuntimeProbeDefinition(t, freshCandidate.Inspection, []string{"--print"})
	if historicalDefinitionDigest == freshDefinitionDigest {
		t.Fatalf("historical runtime definition reused the relaxed probe digest %s", historicalDefinitionDigest)
	}
	actualCapabilityDigest, err := providerinspection.RuntimeCapabilityDigest(*existing.Inspection)
	if err != nil {
		t.Fatal(err)
	}
	expectedInspection, err := providerinspection.NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: existing.Inspection.Executable, SHA256: existing.Inspection.ExecutableSHA256},
		existing.Inspection.Directory,
		existing.Inspection.Environment,
		providercontract.RuntimeCapability{RequiredFlags: wantFlags},
	)
	if err != nil {
		t.Fatal(err)
	}
	expectedCapabilityDigest, err := providerinspection.RuntimeCapabilityDigest(expectedInspection)
	if err != nil {
		t.Fatal(err)
	}
	freshCapabilityDigest, err := providerinspection.RuntimeCapabilityDigest(*freshCandidate.Inspection)
	if err != nil {
		t.Fatal(err)
	}
	requireHistoricalCapabilityDigest(t, actualCapabilityDigest, expectedCapabilityDigest, freshCapabilityDigest)
	rebuilt, err := existing.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	clprofilefixture.RequireRebuiltHistoricalProfile(t, reference, current, rebuilt)
	// A stored predicate cannot authorize a different permission contract.
	meta.EffectiveConfig.Approval = clargs.NativeHistoricalPermission(mode)
	if !interactive && historicalPermissionAccepted(request, meta) {
		t.Fatal("historical predicate accepted with incompatible permission mode")
	}
}

func requireHistoricalCapabilityDigest(t *testing.T, actual, expected, fresh string) {
	t.Helper()
	if actual != expected || actual == fresh {
		t.Fatalf("runtime capability digest changed: historical=%s want=%s fresh=%s", actual, expected, fresh)
	}
}

func historicalPermissionAccepted(request taskspec.TaskRecord, meta taskmeta.MetaRecord) bool {
	_, err := PrepareExistingCandidate(request, meta, os.Environ())
	return err == nil
}
