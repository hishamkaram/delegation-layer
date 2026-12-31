package app

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationidentity"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchdir"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	codexcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	tasksuccessorbind "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

type codexContractFixture struct {
	store   *taskdir.Store
	request taskspec.TaskRecord
	meta    metarecord.MetaRecord
	flags   []string
}

func newCodexContractFixture(t *testing.T, mode, version string) codexContractFixture {
	t.Helper()
	home, err := os.UserHomeDir()
	admissionprofilefixture.RequireAppTest(t, err)
	base := scratchdir.New(t, home, ".delegate-codex-contract-")
	base, err = filepath.EvalSymlinks(base)
	admissionprofilefixture.RequireAppTest(t, err)
	admissionprofilefixture.RequireAppTest(t, os.MkdirAll(filepath.Join(base, "home", ".codex"), 0o700))
	cliDir := supervisorfixturepaths.CanonicalTempDir(t)
	admissionprofilefixture.RequireAppTest(t, os.WriteFile(filepath.Join(cliDir, "codex"), []byte("#!/bin/sh\ncase $1 in\n--version) printf 'codex fixture\\n' ;;\n*) printf '%s\\n' '-c --sandbox --cd --output-last-message --json --color' ;;\nesac\n"), 0o700))
	t.Setenv("PATH", cliDir)
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(base, "home", ".codex"))
	catalog := nativecatalog.New()
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(base, "state"), catalog.Registry())
	admissionprofilefixture.RequireAppTest(t, err)
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, store.Close()) })
	request := inspectionfixture.NewInspectionRequest(t, store)
	request.Provider, request.Mode, request.RequestedConfig.Permission = codexcontract.Provider, mode, mode
	candidate, err := catalog.Candidate(request, os.Environ())
	admissionprofilefixture.RequireAppTest(t, err)
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, true)
	admissionprofilefixture.RequireAppTest(t, err)
	meta := tasktaskmeta.NewMeta(request, profile, admissioncleanupfixture.ContinuationSupervisorRef(store.Root, strings.Repeat("a", 64), filepath.Join(base, "supervisor.sock")), "", metarecord.RunnerOwnershipManaged, "app-test")
	for _, interpreter := range codex.Registration().Interpreters {
		ref := interpreter.Reference()
		if ref.Adapter == codexcontract.Provider && ref.Mode == mode && ref.Version == version {
			meta.Predicate = ref
		}
	}
	if meta.Predicate.Version != version {
		t.Fatalf("missing recorded Codex contract %s/%s", mode, version)
	}
	flags := []string{"-c", "--sandbox", "--cd", "--output-last-message", "--json", "--color"}
	if version != "runtime-reported-v3" {
		flags = append(flags, "--skip-git-repo-check")
	}
	cli, err := providercli.LocateCLIPath(profile.Plan.Executable)
	admissionprofilefixture.RequireAppTest(t, err)
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, meta.Environment,
		providercontract.RuntimeCapability{HelpArgs: []string{"exec"}, RequiredFlags: flags})
	admissionprofilefixture.RequireAppTest(t, err)
	meta.RuntimePreflightSHA256, err = providerinspection.RuntimeCapabilityDigest(definition)
	admissionprofilefixture.RequireAppTest(t, err)
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	admissionprofilefixture.RequireAppTest(t, err)
	admissionprofilefixture.RequireAppTest(t, td.Close())
	return codexContractFixture{store: store, request: request, meta: meta, flags: flags}
}

func TestCodexPendingRuntimeV3Reconstruction(t *testing.T) {
	for _, mode := range []string{codexcontract.Mode, codexcontract.WorkspaceWriteMode} {
		t.Run(mode, func(t *testing.T) {
			fixture := newCodexContractFixture(t, mode, "runtime-reported-v3")
			td, err := fixture.store.OpenTask(fixture.request.TaskID)
			admissionprofilefixture.RequireAppTest(t, err)
			t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, td.Close()) })
			request, meta, err := td.PreparedRecords()
			admissionprofilefixture.RequireAppTest(t, err)
			before, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
			admissionprofilefixture.RequireAppTest(t, err)
			profile, err := prepareMatchedProfile(Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), Catalog: nativecatalog.New()}, fixture.store.Root, *request, *meta)
			admissionprofilefixture.RequireAppTest(t, err)
			assertCodexRecordedProfile(t, fixture, profile, false)
			if profile.Plan.RuntimePreflightSHA256 != meta.RuntimePreflightSHA256 {
				t.Fatal("pending plan lost its recorded capability digest")
			}
			after, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
			admissionprofilefixture.RequireAppTest(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("reconstruction mutated metadata")
			}
			if _, err := os.Lstat(filepath.Join(fixture.store.Root, "inspections")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("static reconstruction created inspection state: %v", err)
			}
		})
	}
}

func TestCodexContinuationPreservesRecordedContract(t *testing.T) {
	for _, mode := range []string{codexcontract.Mode, codexcontract.WorkspaceWriteMode} {
		for _, version := range []string{"runtime-reported-v3", "runtime-reported-v4", "runtime-reported-v5"} {
			t.Run(mode+"/"+version, func(t *testing.T) {
				fixture := newCodexContractFixture(t, mode, version)
				td, err := fixture.store.OpenTask(fixture.request.TaskID)
				admissionprofilefixture.RequireAppTest(t, err)
				if writeErr := continuationidentity.Record(t, td, codexcontract.Provider, "11111111-1111-4111-8111-111111111111"); writeErr != nil {
					t.Fatal(writeErr)
				}
				prior, err := tasksessionref.ContinuationPrior(td, &fixture.request)
				admissionprofilefixture.RequireAppTest(t, err)
				admissionprofilefixture.RequireAppTest(t, td.Close())
				options, _, err := tasksuccessorbind.ContinuationOptionsForTask(fixture.store, dispatchOptions(Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), Catalog: nativecatalog.New()}, true), fixture.request.TaskID)
				admissionprofilefixture.RequireAppTest(t, err)
				next := fixture.request
				next.TaskID, next.PriorSession = strings.Repeat("b", 32), prior
				candidate, err := options.Creation.Admission.Profiles.Prepare(fixture.store.Root, next)
				admissionprofilefixture.RequireAppTest(t, err)
				if !slices.Equal(candidate.Inspection.Runtime.RequiredFlags, fixture.flags) {
					t.Fatalf("continuation requirements drifted: %+v", candidate.Inspection.Runtime)
				}
				profile, err := admissionprofile.ProfileForAdmission(candidate, next, true)
				admissionprofilefixture.RequireAppTest(t, err)
				assertCodexRecordedProfile(t, fixture, profile, true)
			})
		}
	}
}

func assertCodexRecordedProfile(t *testing.T, fixture codexContractFixture, profile providerprofile.PreparedProfile, resume bool) {
	t.Helper()
	want := []string{
		"exec", "--json", "--color", "never", "--sandbox", fixture.request.Mode,
		"-c", `approval_policy="never"`, "--cd", fixture.request.CanonicalCwd, "--output-last-message", "",
	}
	if fixture.meta.Predicate.Version != "runtime-reported-v3" {
		want = append(want, "--skip-git-repo-check")
	}
	if resume {
		want = append(want, "resume", "11111111-1111-4111-8111-111111111111")
	}
	want = append(want, "-")
	if !slices.Equal(profile.Plan.Arguments, want) || !profile.Plan.Predicate.Equal(fixture.meta.Predicate) ||
		profile.ObservedVersion != "" || profile.RuntimePreflightSHA256 != fixture.meta.RuntimePreflightSHA256 ||
		!slices.Equal(profile.Plan.OutputArtifacts, []launchfiles.OutputArtifact{{Name: codexcontract.OutputName, ArgumentIndex: 11}}) {
		t.Fatalf("recorded Codex profile changed: %+v want argv=%q", profile, want)
	}
}

func TestCodexMissingNonGitCapabilityRejectsBeforeLaunch(t *testing.T) {
	fixture := newCodexContractFixture(t, codexcontract.Mode, "runtime-reported-v5")
	td, err := fixture.store.OpenTask(fixture.request.TaskID)
	admissionprofilefixture.RequireAppTest(t, err)
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, td.Close()) })
	request, meta, err := td.PreparedRecords()
	admissionprofilefixture.RequireAppTest(t, err)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), Catalog: nativecatalog.New()}
	profile, err := prepareMatchedProfile(deps, fixture.store.Root, *request, *meta)
	admissionprofilefixture.RequireAppTest(t, err)
	permit, err := td.PrepareStart(0)
	admissionprofilefixture.RequireAppTest(t, err)
	starts := 0
	result := execution.Run(td, permit, profile.Plan, execution.Options{
		PreflightPlan: func(scope execution.PreflightScope, _ execution.Plan) (execution.Plan, error) {
			return freshPreflightProfile(deps, fixture.store.Root, *request, *meta, scope)
		},
		Hooks: execution.Hooks{Start: func(command *exec.Cmd) error { starts++; return command.Start() }},
	})
	admissionprofilefixture.RequireAppTest(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if starts != 0 || result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("missing capability launched provider: starts=%d outcome=%+v", starts, result.Outcome)
	}
}
