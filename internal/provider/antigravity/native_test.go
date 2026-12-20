package antigravity

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/environment"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestNativePreparationLeavesProviderConfigurationAlone(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	executable := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(executable, []byte("fixture executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Dir(executable))
	t.Setenv("XDG_DATA_DIRS", "/usr/local/share:/usr/share")
	t.Setenv("GEMINI_API_KEY", "fixture-secret")
	configPath := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	content := []byte(`{"mcpServers":{"example":{"command":"example"}}}`)
	agyfixture.Write(t, configPath, content)
	request := agyfixture.Request()
	request.CanonicalCwd = workspace
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: candidate.Inspection.Executable, SHA256: candidate.Inspection.ExecutableSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !profile.Plan.Predicate.Equal(printstream.NewRecordPrintInterpreter(agycontract.ModeWorkspaceWrite).Reference()) {
		t.Fatalf("fresh workspace profile selected predicate=%+v", profile.Plan.Predicate)
	}
	if profile.Effective.Policy.ProfileRevision != providernative.NativeProfileRevision || len(profile.Effective.Policy.Sources) != 0 {
		t.Fatal("native configuration was inventoried")
	}
	if slices.Contains(profile.Plan.Arguments, "--disable-slash-commands") {
		t.Fatal("native customization disabled")
	}
	assertUnattendedNativeApproval(t, profile, candidate.Inspection.Runtime.RequiredFlags)
	if !slices.Contains(profile.Plan.Environment, "XDG_DATA_DIRS=/usr/local/share:/usr/share") || slices.Contains(profile.Plan.Environment, "GEMINI_API_KEY=fixture-secret") {
		t.Fatal("incorrect discovery or credential environment")
	}
	actual, err := os.ReadFile(configPath)
	if err != nil || string(actual) != string(content) {
		t.Fatal("provider configuration changed")
	}
	assertNativeReconstruction(t, request, profile, facts)
}

func TestNativeReadOnlyUsesPlanWithoutBypass(t *testing.T) {
	request, candidate := prepareReadOnlyNativeCandidate(t)
	facts := readOnlyRuntimeFacts(t, candidate)
	assertReadOnlyProbe(t, candidate)
	profile := finalizeReadOnlyProfile(t, candidate, facts)
	assertReadOnlyProfile(t, profile)
	assertReadOnlyReconstruction(t, request, profile, facts)
}

func prepareReadOnlyNativeCandidate(t *testing.T) (taskspec.TaskRecord, providercandidate.ProfileCandidate) {
	t.Helper()
	home, workspace := agyfixture.Profile(t)
	executable := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(executable, []byte("fixture executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Dir(executable))
	request := agyfixture.Request()
	request.Mode = agycontract.ModeReadOnly
	request.RequestedConfig.Permission = agycontract.ModeReadOnly
	request.CanonicalCwd = workspace
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	return request, candidate
}

func readOnlyRuntimeFacts(t *testing.T, candidate providercandidate.ProfileCandidate) []byte {
	t.Helper()
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: candidate.Inspection.Executable, SHA256: candidate.Inspection.ExecutableSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

func assertReadOnlyProbe(t *testing.T, candidate providercandidate.ProfileCandidate) {
	t.Helper()
	if slices.Contains(candidate.Inspection.Runtime.RequiredFlags, "--dangerously-skip-permissions") {
		t.Fatal("read-only runtime probe retained bypass capability")
	}
}

func finalizeReadOnlyProfile(t *testing.T, candidate providercandidate.ProfileCandidate, facts []byte) providerprofile.PreparedProfile {
	t.Helper()
	profile, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func assertReadOnlyProfile(t *testing.T, profile providerprofile.PreparedProfile) {
	t.Helper()
	if !slices.Contains(profile.Plan.Arguments, "--sandbox") {
		t.Fatal("read-only native argv omitted sandbox")
	}
	if !slices.Contains(profile.Plan.Arguments, "plan") {
		t.Fatal("read-only native argv omitted plan mode")
	}
	if slices.Contains(profile.Plan.Arguments, "--dangerously-skip-permissions") {
		t.Fatalf("read-only native argv=%q", profile.Plan.Arguments)
	}
	if profile.Effective.Containment != agycontract.ModeReadOnly {
		t.Fatalf("read-only containment=%q", profile.Effective.Containment)
	}
	if profile.Effective.Approval != "plan" {
		t.Fatalf("read-only approval=%q", profile.Effective.Approval)
	}
	if !profile.Plan.Predicate.Equal(printstream.NewRecordPrintInterpreter(agycontract.ModeReadOnly).Reference()) {
		t.Fatalf("read-only predicate=%+v", profile.Plan.Predicate)
	}
}

func assertReadOnlyReconstruction(t *testing.T, request taskspec.TaskRecord, profile providerprofile.PreparedProfile, facts []byte) {
	t.Helper()
	reconstructed, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: profile.Plan.Predicate, EffectiveConfig: profile.Effective}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	replay, err := reconstructed.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !effectivepolicy.CompareEffectiveConfigs(profile.Effective, replay.Effective) {
		t.Fatal("read-only effective configuration changed during reconstruction")
	}
	if !slices.Equal(profile.Plan.Arguments, replay.Plan.Arguments) {
		t.Fatal("read-only arguments changed during reconstruction")
	}
	if !profile.Plan.Predicate.Equal(replay.Plan.Predicate) {
		t.Fatal("read-only predicate changed during reconstruction")
	}
	for _, historicalPredicate := range []predicateref.PredicateRef{
		printstream.NewHistoricalCurrentPrintInterpreterForMode(agycontract.ModeReadOnly).Reference(),
		printstream.NewHistoricalRecordPrintInterpreter(agycontract.ModeReadOnly).Reference(),
	} {
		reconstructed, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: historicalPredicate, EffectiveConfig: profile.Effective, Environment: profile.Plan.Environment}, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		replay, err := reconstructed.Finalize(facts, time.Now())
		if err != nil || !replay.Plan.Predicate.Equal(historicalPredicate) {
			t.Fatalf("historical read-only predicate changed: got=%+v want=%+v err=%v", replay.Plan.Predicate, historicalPredicate, err)
		}
	}
}

func assertUnattendedNativeApproval(t *testing.T, profile providerprofile.PreparedProfile, requiredFlags []string) {
	t.Helper()
	if !slices.Contains(profile.Plan.Arguments, "--dangerously-skip-permissions") ||
		!slices.Contains(profile.Plan.Arguments, "--sandbox") || profile.Effective.Approval != agyapproval.Unattended ||
		!slices.Contains(requiredFlags, "--dangerously-skip-permissions") {
		t.Fatal("unattended native execution was not requested and recorded")
	}
}

func assertNativeReconstruction(t *testing.T, request taskspec.TaskRecord, profile providerprofile.PreparedProfile, facts []byte) {
	t.Helper()
	reconstructed, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: profile.Plan.Predicate, EffectiveConfig: profile.Effective}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	replay, err := reconstructed.Finalize(facts, time.Now())
	if err != nil || !effectivepolicy.CompareEffectiveConfigs(profile.Effective, replay.Effective) || !slices.Equal(profile.Plan.Arguments, replay.Plan.Arguments) {
		t.Fatal("native profile reconstruction changed")
	}
	assertHistoricalPredicateReconstruction(t, request, profile, facts, []predicateref.PredicateRef{
		printstream.NewPrintInterpreter().Reference(),
		printstream.NewHistoricalCurrentPrintInterpreterForMode(agycontract.ModeWorkspaceWrite).Reference(),
		printstream.NewHistoricalRecordPrintInterpreter(agycontract.ModeWorkspaceWrite).Reference(),
	})
	historical, err := providernative.NativeEffectiveConfig(request, profile.WritableRoots, profile.Effective.Policy.RuntimeSHA256, "accept-edits")
	if err != nil {
		t.Fatal(err)
	}
	oldCandidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{EffectiveConfig: historical, Environment: profile.Plan.Environment}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	oldProfile, err := oldCandidate.Finalize(facts, time.Now())
	if err != nil || !effectivepolicy.CompareEffectiveConfigs(historical, oldProfile.Effective) ||
		slices.Contains(oldProfile.Plan.Arguments, "--dangerously-skip-permissions") ||
		slices.Contains(oldCandidate.Inspection.Runtime.RequiredFlags, "--dangerously-skip-permissions") {
		t.Fatal("historical native task approval was escalated")
	}
	wantOldArguments := slices.DeleteFunc(slices.Clone(profile.Plan.Arguments), func(argument string) bool { return argument == "--dangerously-skip-permissions" })
	if !slices.Equal(oldProfile.Plan.Arguments, wantOldArguments) {
		t.Fatal("historical native launch arguments changed")
	}
	if _, err = PrepareExistingCandidate(request, taskmeta.MetaRecord{}, os.Environ()); err == nil {
		t.Fatal("historical configuration restrictions silently relaxed")
	}
}

func assertHistoricalPredicateReconstruction(t *testing.T, request taskspec.TaskRecord, profile providerprofile.PreparedProfile, facts []byte, predicates []predicateref.PredicateRef) {
	t.Helper()
	for _, predicate := range predicates {
		candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: predicate, EffectiveConfig: profile.Effective, Environment: profile.Plan.Environment}, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		replay, err := candidate.Finalize(facts, time.Now())
		if err != nil || !replay.Plan.Predicate.Equal(predicate) {
			t.Fatalf("historical workspace predicate changed: got=%+v want=%+v err=%v", replay.Plan.Predicate, predicate, err)
		}
	}
}

func TestNativeEnvironmentReconstructsRuntimePaths(t *testing.T) {
	home := t.TempDir()
	initial, err := agyenv.Prepare([]string{"HOME=" + home, "GOPATH=" + filepath.Join(home, "custom-go"), "GOCACHE=" + filepath.Join(home, "custom-cache"), "XDG_DATA_DIRS=/usr/share", "XDG_DATA_HOME=" + filepath.Join(home, "native-data")}, true)
	if err != nil {
		t.Fatal(err)
	}
	reconstructed, err := agyenv.Prepare(initial.Values, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(initial.WritableRoots, reconstructed.WritableRoots) || !slices.Equal(initial.Values, reconstructed.Values) {
		t.Fatal("native runtime paths drifted after environment reconstruction")
	}
}

func TestSSHSessionIndicatorsLeaveNonNativeEnvironmentUnchanged(t *testing.T) {
	values := []string{"HOME=" + t.TempDir()}
	want, err := agyenv.Prepare(values, false)
	if err != nil {
		t.Fatal(err)
	}
	values = append(values, testSSHConnectionEntry, testSSHClientEntry, testSSHTTYEntry)
	got, err := agyenv.Prepare(values, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Values, want.Values) || !slices.Equal(got.WritableRoots, want.WritableRoots) {
		t.Fatal("native SSH session support changed the non-native environment")
	}
}

func TestNativeEnvironmentReservesDiscoveryRootsAndRejectsRelativePaths(t *testing.T) {
	home := t.TempDir()
	configHome := filepath.Join(home, "config")
	configA := filepath.Join(home, "config-a")
	configB := filepath.Join(home, "config-b")
	dataHome := filepath.Join(home, "data")
	dataA := filepath.Join(home, "data-a")
	dataB := filepath.Join(home, "data-b")
	stateHome := filepath.Join(home, "state")
	geminiHome := filepath.Join(home, "gemini")
	agyHome := filepath.Join(home, "agy")
	values := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + configHome,
		"XDG_CONFIG_DIRS=" + configA + string(filepath.ListSeparator) + configB,
		"XDG_DATA_HOME=" + dataHome,
		"XDG_DATA_DIRS=" + dataA + string(filepath.ListSeparator) + dataB,
		"XDG_STATE_HOME=" + stateHome,
		"GEMINI_HOME=" + geminiHome,
		"AGY_HOME=" + agyHome,
	}
	environment, err := agyenv.Prepare(values, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{configHome, configA, configB, dataHome, dataA, dataB, stateHome, geminiHome, agyHome} {
		canonical, pathErr := config.CanonicalizePath(root)
		if pathErr != nil || !slices.Contains(environment.WritableRoots, canonical) {
			t.Fatalf("discovery root %q was not reserved: %q", root, environment.WritableRoots)
		}
	}
	for _, entry := range []string{"XDG_CONFIG_HOME=relative", "XDG_DATA_DIRS=relative:/absolute", "GEMINI_HOME=relative"} {
		if _, err := agyenv.Prepare([]string{"HOME=" + home, entry}, true); err == nil {
			t.Fatalf("relative discovery path accepted: %s", entry)
		}
	}
}

func TestNativeReconstructionRetainsRecordedWritableRoots(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	executable := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(executable, []byte("fixture executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	values := []string{
		"HOME=" + home,
		"PATH=" + filepath.Dir(executable),
		"XDG_DATA_DIRS=" + filepath.Join(home, "new-discovery-root"),
		"XDG_CONFIG_HOME=relative",
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Dir(executable))
	request := agyfixture.Request()
	request.CanonicalCwd = workspace
	candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{
		Environment: values,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Approval: "accept-edits", Policy: &effectivepolicy.PolicyDetails{
			ProfileRevision: providernative.NativeProfileRevision,
			WritableRoots:   []string{"/tmp", filepath.Join(home, ".gemini")},
		}},
	}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/tmp", filepath.Join(home, ".gemini")}
	if !slices.Equal(candidate.WritableRoots, want) {
		t.Fatalf("reconstruction changed recorded roots: got=%q want=%q", candidate.WritableRoots, want)
	}
	if slices.Contains(candidate.WritableRoots, filepath.Join(home, "new-discovery-root")) {
		t.Fatal("current discovery root was added to an admitted task")
	}
}
