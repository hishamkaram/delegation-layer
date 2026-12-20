package contributorprovider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/contributorprovider/protocol"
)

func TestDescriptionExposesFixtureCapabilitiesWithoutLiveProbes(t *testing.T) {
	description := Description()
	if description.ID != Provider || !description.Discoverable || !slices.Equal(description.SupportedOptions, []string{providercontract.OptionContinuation}) {
		t.Fatalf("unexpected description: %+v", description)
	}
	if !slices.Equal(description.SupportedModes, []string{Mode}) {
		t.Fatalf("unexpected supported modes: %+v", description.SupportedModes)
	}
	if len(description.Runtime.RequiredFlags) == 0 {
		t.Fatalf("runtime flag requirements are missing: %+v", description)
	}
	if _, err := commonprovider.NewCatalog(Registration()); err != nil {
		t.Fatalf("registration was rejected: %v", err)
	}
}

func TestPrepareBuildsExactPlanAndPolicy(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	request := testRequest(workspace)
	profile := prepareTestProfile(t, request, runtimeDir)
	assertPreparedPlan(t, profile, workspace)
	assertPreparedInputs(t, profile, runtimeDir)
	assertPreparedPolicy(t, profile, workspace, runtimeDir)
	if err := profile.Validate(request); err != nil {
		t.Fatalf("prepared profile failed validation: %v", err)
	}
	for _, child := range []string{"sessions", "launches", "completions"} {
		if _, err := os.Lstat(filepath.Join(runtimeDir, child)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("preparation mutated absent runtime child %s: %v", child, err)
		}
	}
}

func assertPreparedPlan(t *testing.T, profile providerprofile.PreparedProfile, workspace string) {
	t.Helper()
	wantArguments := []string{"--runtime-config", "", "--tools-config", "", "--output", "", "--task-id", testTaskID, "--session-id", "session-" + testTaskID}
	if !slices.Equal(profile.Plan.Arguments, wantArguments) {
		t.Fatalf("argv = %#v, want %#v", profile.Plan.Arguments, wantArguments)
	}
	if profile.Plan.Executable != "/test/bin/provider" || profile.Plan.Directory != workspace || profile.Plan.Environment == nil || len(profile.Plan.Environment) != 0 {
		t.Fatalf("unexpected plan identity: %+v", profile.Plan)
	}
	if !profile.Plan.Predicate.Equal(Reference()) || profile.Plan.OutputWriterContract != OutputWriterContract {
		t.Fatalf("unexpected plan contract: %+v", profile.Plan)
	}
	if len(profile.Plan.OutputArtifacts) != 1 || profile.Plan.OutputArtifacts[0] != (launchfiles.OutputArtifact{Name: OutputName, ArgumentIndex: 5}) {
		t.Fatalf("unexpected output declarations: %+v", profile.Plan.OutputArtifacts)
	}
}

func assertPreparedInputs(t *testing.T, profile providerprofile.PreparedProfile, runtimeDir string) {
	t.Helper()
	if len(profile.Plan.InputFiles) != 2 || profile.Plan.InputFiles[0].Name != RuntimeInputName || profile.Plan.InputFiles[0].ArgumentIndex != 1 || profile.Plan.InputFiles[1].Name != ToolsInputName || profile.Plan.InputFiles[1].ArgumentIndex != 3 {
		t.Fatalf("unexpected input declarations: %+v", profile.Plan.InputFiles)
	}
	var runtimeConfig protocol.RuntimeConfig
	if err := controlrecord.DecodeStrict([]byte(profile.Plan.InputFiles[0].Content), &runtimeConfig); err != nil {
		t.Fatal(err)
	}
	if runtimeConfig.SchemaVersion != protocol.SchemaVersion || runtimeConfig.RuntimeDir != runtimeDir {
		t.Fatalf("runtime input = %+v", runtimeConfig)
	}
	var toolsConfig protocol.ToolsConfig
	if err := controlrecord.DecodeStrict([]byte(profile.Plan.InputFiles[1].Content), &toolsConfig); err != nil {
		t.Fatal(err)
	}
	if toolsConfig.SchemaVersion != protocol.SchemaVersion || toolsConfig.WorkspaceWrite || len(toolsConfig.AllowedTools) != 0 {
		t.Fatalf("tools input = %+v", toolsConfig)
	}
}

func assertPreparedPolicy(t *testing.T, profile providerprofile.PreparedProfile, workspace, runtimeDir string) {
	t.Helper()
	if profile.Effective.Policy == nil || profile.Effective.Policy.ProfileRevision == "" || profile.Effective.Policy.RuntimeSHA256 == "" || profile.Effective.Policy.Workspace != workspace || !slices.Equal(profile.Effective.Policy.WritableRoots, []string{runtimeDir}) {
		t.Fatalf("unexpected effective policy: %+v", profile.Effective)
	}
	withoutDigest := profile.Effective
	withoutDigest.Digest = ""
	encoded, err := controlrecord.MarshalCanonical(withoutDigest)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Effective.Digest != taskdigest.ComputeSHA256(encoded) {
		t.Fatal("effective digest was not computed from canonical empty-digest policy")
	}
}

func TestPrepareContinuationUsesExactPriorSession(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	request := testRequest(workspace)
	request.PriorSession = &taskspec.PriorSession{Provider: Provider, ConversationID: "session-cccccccccccccccccccccccccccccccc", PredecessorTaskID: "dddddddddddddddddddddddddddddddd"}
	profile := prepareTestProfile(t, request, runtimeDir)
	want := []string{"--runtime-config", "", "--tools-config", "", "--output", "", "--task-id", testTaskID, "--session-id", request.PriorSession.ConversationID, "--resume"}
	if !slices.Equal(profile.Plan.Arguments, want) {
		t.Fatalf("continuation argv = %#v, want %#v", profile.Plan.Arguments, want)
	}
}

func TestPrepareRejectsBriefOutsideFixtureBound(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	identity := testRuntimeIdentity()
	for _, briefLength := range []int64{0, -1, int64(MaxBriefBytes) + 1} {
		t.Run(fmt.Sprintf("length-%d", briefLength), func(t *testing.T) {
			request := testRequest(workspace)
			request.BriefLength = briefLength
			if _, err := prepareWithDependencies(request, prepareDependencies{Identity: identity, RuntimeDir: runtimeDir}); !errors.Is(err, ErrUnsupportedProfile) {
				t.Fatalf("brief length %d was accepted: %v", briefLength, err)
			}
		})
	}
	request := testRequest(workspace)
	request.BriefLength = MaxBriefBytes
	if _, err := prepareWithDependencies(request, prepareDependencies{Identity: identity, RuntimeDir: runtimeDir}); err != nil {
		t.Fatalf("fixture maximum brief length was rejected: %v", err)
	}
}

func TestPrepareRejectsWorkspaceRuntimeOverlapAndIdentityDrift(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	request := testRequest(workspace)
	identity := testRuntimeIdentity()
	cases := []struct {
		name string
		deps prepareDependencies
	}{
		{name: "workspace runtime overlap", deps: prepareDependencies{Identity: identity, RuntimeDir: workspace}},
		{name: "blank version", deps: prepareDependencies{Identity: runtimeIdentity{Executable: identity.Executable, Version: " ", SHA256: identity.SHA256}, RuntimeDir: runtimeDir}},
		{name: "malformed digest", deps: prepareDependencies{Identity: runtimeIdentity{Executable: identity.Executable, SHA256: "invalid"}, RuntimeDir: runtimeDir}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prepareWithDependencies(request, tc.deps); !errors.Is(err, ErrUnsupportedProfile) {
				t.Fatalf("invalid preparation was accepted: %v", err)
			}
		})
	}
	changedDigest := runtimeIdentity{Executable: identity.Executable, Version: identity.Version, SHA256: strings.Repeat("f", 64)}
	if _, err := prepareWithDependencies(request, prepareDependencies{Identity: changedDigest, RuntimeDir: runtimeDir}); err != nil {
		t.Fatalf("valid runtime digest change was rejected: %v", err)
	}
	if err := validateStaticIdentity(runtimeIdentity{Executable: identity.Executable}); err != nil {
		t.Fatalf("static discovery without a provider digest was refused: %v", err)
	}
	if err := validateStaticIdentity(runtimeIdentity{Executable: identity.Executable, SHA256: "invalid"}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("malformed present provider digest was accepted: %v", err)
	}
	// A current supervised probe observes only the installed path.
	profile, err := prepareWithDependencies(request, prepareDependencies{Identity: runtimeIdentity{Executable: identity.Executable}, RuntimeDir: runtimeDir})
	if err != nil || profile.ObservedVersion != "" || profile.Effective.Policy.RuntimeSHA256 != "" {
		t.Fatalf("path-only runtime observation was refused or embellished: profile=%+v err=%v", profile, err)
	}
}

func TestPrepareRejectsNonCanonicalOrMissingRuntime(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	request := testRequest(workspace)
	identity := testRuntimeIdentity()
	for _, runtimePath := range []string{filepath.Join(runtimeDir, "missing"), runtimeDir + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(runtimeDir)} {
		if _, err := prepareWithDependencies(request, prepareDependencies{Identity: identity, RuntimeDir: runtimePath}); !errors.Is(err, ErrUnsupportedProfile) {
			t.Fatalf("runtime path %q was accepted: %v", runtimePath, err)
		}
	}
	if _, err := prepareWithDependencies(request, prepareDependencies{Identity: identity, RuntimeDir: "relative"}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("relative runtime path was accepted: %v", err)
	}
}

func TestPrepareRejectsNonPrivateRuntimeDirectories(t *testing.T) {
	identity := testRuntimeIdentity()
	cases := []struct {
		name  string
		setup func(string) error
	}{
		{name: "runtime mode", setup: func(path string) error { return os.Chmod(path, 0o755) }},
		{name: "child mode", setup: func(path string) error {
			child := filepath.Join(path, "sessions")
			if err := os.Mkdir(child, 0o700); err != nil {
				return err
			}
			return os.Chmod(child, 0o755)
		}},
		{name: "child file", setup: func(path string) error { return os.WriteFile(filepath.Join(path, "launches"), nil, 0o600) }},
		{name: "child symlink", setup: func(path string) error { return os.Symlink(path, filepath.Join(path, "completions")) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace, runtimeDir := separateDirectories(t)
			if err := tc.setup(runtimeDir); err != nil {
				t.Fatal(err)
			}
			request := testRequest(workspace)
			if _, err := prepareWithDependencies(request, prepareDependencies{Identity: identity, RuntimeDir: runtimeDir}); !errors.Is(err, ErrUnsupportedProfile) {
				t.Fatalf("invalid private runtime layout was accepted: %v", err)
			}
		})
	}
}

func TestPrepareAcceptsPrivateExistingRuntimeChildren(t *testing.T) {
	workspace, runtimeDir := separateDirectories(t)
	for _, child := range []string{"sessions", "launches", "completions"} {
		if err := os.Mkdir(filepath.Join(runtimeDir, child), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	profile := prepareTestProfile(t, testRequest(workspace), runtimeDir)
	if profile.Plan.Directory != workspace {
		t.Fatalf("prepared profile changed workspace: %q", profile.Plan.Directory)
	}
}

func TestResolveRuntimeDirectoryRequiresExplicitCanonicalDirectory(t *testing.T) {
	if _, err := resolveRuntimeDirectory([]string{contributorRuntimeEnvironment + "="}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("missing runtime was accepted: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := resolveRuntimeDirectory([]string{contributorRuntimeEnvironment + "=" + missing}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("missing runtime directory was accepted: %v", err)
	}
	privateRoot := t.TempDir()
	if err := os.Chmod(privateRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveRuntimeDirectory([]string{contributorRuntimeEnvironment + "=" + privateRoot}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("non-private runtime directory was accepted: %v", err)
	}
}

func TestResolveRuntimeDirectoryUsesSelectedEnvironmentOverAmbient(t *testing.T) {
	selected, ambient := privateDirectory(t, "selected"), privateDirectory(t, "ambient")
	t.Setenv(contributorRuntimeEnvironment, ambient)
	got, err := resolveRuntimeDirectory([]string{"HOME=/h", contributorRuntimeEnvironment + "=" + selected, contributorRuntimeEnvironment + "=" + ambient})
	if err != nil || got != selected {
		t.Fatalf("selected runtime directory = %q, %v; want %q", got, err, selected)
	}
	if _, err = resolveRuntimeDirectory([]string{contributorRuntimeEnvironment + "=" + filepath.Join(selected, "missing")}); !errors.Is(err, ErrUnsupportedProfile) {
		t.Fatalf("invalid selected runtime fell back to the ambient value: %v", err)
	}
}

func TestResolveRuntimeDirectoryIgnoresAmbientWhenSelectedValueIsAbsent(t *testing.T) {
	t.Setenv(contributorRuntimeEnvironment, privateDirectory(t, "ambient"))
	siblingRuntime := filepath.Join(filepath.Dir(filepath.Dir(mustExecutable(t))), "provider-runtime")
	for name, environment := range map[string][]string{"nil": nil, "empty": {}, "empty value": {contributorRuntimeEnvironment + "="}} {
		got, err := resolveRuntimeDirectory(environment)
		if got == os.Getenv(contributorRuntimeEnvironment) {
			t.Fatalf("%s environment used the ambient runtime override %q", name, got)
		}
		if err == nil && got != siblingRuntime {
			t.Fatalf("%s environment resolved %q, want sibling runtime %q", name, got, siblingRuntime)
		}
	}
}

func privateDirectory(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	canonical, err := config.CanonicalizePath(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func mustExecutable(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := config.CanonicalizePath(executable)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func separateDirectories(t *testing.T) (string, string) {
	t.Helper()
	parent := t.TempDir()
	workspace := filepath.Join(parent, "workspace")
	runtimeDir := filepath.Join(parent, "runtime")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	canonicalWorkspace, err := config.CanonicalizePath(workspace)
	if err != nil {
		t.Fatal(err)
	}
	canonicalRuntime, err := config.CanonicalizePath(runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	return canonicalWorkspace, canonicalRuntime
}

func testRequest(workspace string) taskspec.TaskRecord {
	return taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: testRootID, TaskID: testTaskID, Provider: Provider, Mode: Mode, CanonicalCwd: workspace, RequestedConfig: taskrequest.TaskConfig{Permission: Mode, Budget: "1m0s"}, BudgetNanos: int64(time.Minute), BriefSHA256: strings.Repeat("a", 64), BriefLength: 1}
}

func prepareTestProfile(t *testing.T, request taskspec.TaskRecord, runtimeDir string) providerprofile.PreparedProfile {
	t.Helper()
	profile, err := prepareWithDependencies(request, prepareDependencies{Identity: testRuntimeIdentity(), RuntimeDir: runtimeDir})
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func testRuntimeIdentity() runtimeIdentity {
	return runtimeIdentity{Executable: "/test/bin/provider", Version: Version, SHA256: taskdigest.ComputeSHA256([]byte("test provider"))}
}
