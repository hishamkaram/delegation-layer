package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"
	modelfixture "github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery/testsupport"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestModelDiscoveryUsesStateRootManagedExecutables(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	bundle := supervisorfixturepaths.CanonicalTempDir(t)
	delegate := filepath.Join(bundle, "delegate")
	runner := filepath.Join(bundle, "delegate-run")
	client := filepath.Join(bundle, "pueue")
	daemon := filepath.Join(bundle, "pueued")
	execfixture.WriteExecutable(t, delegate, "delegate")
	execfixture.WriteExecutable(t, runner, "runner")
	execfixture.WriteExecutable(t, client, "client")
	execfixture.WriteExecutable(t, daemon, "daemon")
	args, queueRepairRunner, err := prepareModelDiscoveryExecutables(Arguments{}, Dependencies{
		InitialSupervisorExecutable: delegate,
		RunnerExecutable:            runner,
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if args.Runner != runner || queueRepairRunner != args.Runner || args.runnerOwnership != metarecord.RunnerOwnershipManaged {
		t.Fatalf("model discovery executable paths or ownership are not durable and managed: runner=%q repair=%q ownership=%q", args.Runner, queueRepairRunner, args.runnerOwnership)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("model discovery created executable inventory: %v", err)
	}
}

// modelsTMPDIRProbeScript records the TMPDIR of every supervisor control
// launch, a control-allowlisted value the bound resolution never overrides.
const modelsTMPDIRProbeScript = `#!/bin/sh
printf '%s' "${TMPDIR-unset}" > "$(dirname "$0")/tmpdir-seen"
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  *) exit 64 ;;
esac
`

func TestModelDiscoverySupervisorControlUsesSelectedScope(t *testing.T) {
	base := supervisorfixturepaths.CanonicalTempDir(t)
	selectedTmp, ambientTmp := filepath.Join(base, "selected-tmp"), filepath.Join(base, "ambient-tmp")
	for _, directory := range []string{selectedTmp, ambientTmp} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	probe, configPath := filepath.Join(base, "pueue"), filepath.Join(base, "pueue.json")
	if err := os.WriteFile(probe, []byte(modelsTMPDIRProbeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	admissionruntimefixture.WriteUncertainGroupSupervisorConfig(t, base, configPath, "scope", filepath.Join(base, "status.json"), filepath.Join(base, "status-after.json"))
	runner := filepath.Join(base, "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	store := supervisorfixtureinspection.NewInspectionStore(t)
	workspace := supervisorfixturepaths.CanonicalTempDir(t)
	environment := []string{"PROVIDER_PROFILE=fixture"}
	digest := taskdigest.ComputeSHA256([]byte("fake"))
	definition := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: "/fake/provider", ExecutableSHA256: digest,
		Directory: workspace, Environment: environment, OutputLimit: providerinspection.MaxInspectionOutput,
		Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/fake/provider", ExecutableSHA256: digest, Directory: workspace, Environment: environment, RequiredFlags: []string{"--fixture"}},
	}
	deps := Dependencies{
		Environment:                 []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + selectedTmp},
		InitialSupervisorExecutable: probe,
	}
	t.Setenv("TMPDIR", ambientTmp)

	_, supervisor, _, err := prepareModelDiscoverySupervisor(Arguments{Values: commandinput.Values{PueueConfig: configPath, Runner: runner}}, deps, store, providercandidate.ProfileCandidate{Directory: workspace, Inspection: &definition})
	if supervisor != nil {
		t.Cleanup(func() {
			if closeErr := supervisor.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	seen, readErr := os.ReadFile(filepath.Join(base, "tmpdir-seen"))
	if readErr != nil {
		t.Fatalf("probe supervisor was not launched (discovery error %v): %v", err, readErr)
	}
	if string(seen) != selectedTmp {
		t.Fatalf("model discovery supervisor control launched with TMPDIR=%q, want selected %q (ambient %q)", seen, selectedTmp, ambientTmp)
	}
}

func TestModelDiscoveryPrivatePreparationUsesCapturedRoutingFault(t *testing.T) {
	t.Setenv(infraorigin.OriginEnvironment, "malformed original invocation")
	clientPath := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "pueue")
	execfixture.WriteExecutable(t, clientPath, "#!/bin/sh\nprintf 'pueue 4.0.4\\n'\n")
	execfixture.WriteExecutable(t, filepath.Join(filepath.Dir(clientPath), "pueued"), "#!/bin/sh\nexit 0\n")
	deps := (Dependencies{Environment: []string{}, InitialSupervisorExecutable: clientPath}).withCapturedEnvironmentContext(t.Context())
	if deps.invocationSource == nil || !errors.Is(deps.invocationSource.Err(), infraorigin.ErrIdentity) {
		t.Fatal("fixture did not capture malformed actual source")
	}
	store := supervisorfixtureinspection.NewInspectionStore(t)
	client, err := preparePrivateAdmissionSupervisor(deps, store, pueue.Options{Environment: []string{}})
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("model discovery bypassed independent routing: %v", err)
	}
	if _, statErr := os.Lstat(supervisorroot.ConfigPath(store.Root)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("invalid source prepared private daemon configuration: %v", statErr)
	}
}

type modelsFailureCase struct {
	name       string
	args       func(root, cwd string) []string
	deps       func(t *testing.T, cwd string) Dependencies
	wantExit   int
	wantStatus string
	wantReason string
	wantFail   failureview.Failure
	wantError  string
	// forbidden holds raw cause text that no public output may contain.
	forbidden []string
}

func modelsFixtureDeps(prepareErr error) func(*testing.T, string) Dependencies {
	return func(t *testing.T, cwd string) Dependencies {
		return Dependencies{Catalog: modelfixture.Catalog(t, cwd, prepareErr)}
	}
}

const modelsFailurePrivatePath = "/private/user/state/.supervisor/pueue.yml"

// modelsFailureLeaky wraps a cause with text no public output may contain.
func modelsFailureLeaky(cause error) error {
	return fmt.Errorf("credential %s at %s: %w", modelfixture.Canary, modelsFailurePrivatePath, cause)
}

func runModelsFailureCases(t *testing.T, cases []modelsFailureCase) {
	t.Helper()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := supervisorfixturepaths.CanonicalTempDir(t)
			cwd := supervisorfixturepaths.CanonicalTempDir(t)
			assertModelsFailure(t, test, test.args(root, cwd), test.deps(t, cwd))
		})
	}
}

func TestModelsOperationalFailureExposesTypedFailure(t *testing.T) {
	runModelsFailureCases(t, []modelsFailureCase{
		{
			name: "unknown provider",
			args: func(root, cwd string) []string {
				return []string{"--root", root, "models", "--provider", "missing:provider", "--cwd", cwd}
			},
			deps:       func(*testing.T, string) Dependencies { return Dependencies{} },
			wantExit:   2,
			wantStatus: "unavailable",
			wantReason: "discovery_unavailable",
			wantFail:   failureview.Failure{Code: "invalid_request", ReasonCode: "provider_unknown", Stage: "select-provider", NextAction: "correct_request"},
			wantError:  "Delegate has no provider with this ID. Run delegate providers to list the valid ones, then check --provider.",
		},
		{
			name:       "invalid working directory",
			args:       func(root, _ string) []string { return modelfixture.Arguments(root, root) },
			deps:       modelsFixtureDeps(nil),
			wantExit:   2,
			wantStatus: "failed",
			wantReason: "discovery_failed",
			wantFail:   failureview.Failure{Code: "invalid_request", ReasonCode: "state_placement_rejected", Stage: "validate-request", NextAction: "correct_request"},
			wantError:  "The state root and the working directory overlap, so a task could write Delegate's own records. Choose a --cwd or a --root outside the other.",
		},
		{
			name: "missing working directory",
			args: func(root, cwd string) []string {
				return modelfixture.Arguments(root, filepath.Join(cwd, "none"))
			},
			deps:       modelsFixtureDeps(nil),
			wantExit:   2,
			wantStatus: "unavailable",
			wantReason: "discovery_unavailable",
			wantFail:   failureview.Failure{Code: "invalid_request", ReasonCode: "cwd_unavailable", Stage: "validate-request", NextAction: "correct_request"},
			wantError:  "Delegate cannot use the working directory: it must be an existing directory that you can enter. Check the path given with --cwd; continue uses the directory of the earlier task.",
		},
		{
			name:       "provider preparation",
			args:       modelfixture.Arguments,
			deps:       modelsFixtureDeps(modelsFailureLeaky(errors.New("provider executable rejected"))),
			wantExit:   1,
			wantStatus: "failed",
			wantReason: "discovery_failed",
			wantFail:   failureview.Failure{Code: "provider_preparation_failed", Stage: "prepare-provider", NextAction: "stop_and_report"},
			wantError:  "Delegate could not prepare the selected provider. Run delegate preflight --provider ID with the same options; if it shows no refusal, report this failure with its stage.",
			forbidden:  []string{modelsFailurePrivatePath, "provider executable rejected"},
		},
		{
			name: "supervisor setup",
			args: modelfixture.Arguments,
			deps: func(t *testing.T, cwd string) Dependencies {
				bundle := supervisorfixturepaths.CanonicalTempDir(t)
				runner := filepath.Join(bundle, "delegate-run")
				execfixture.WriteExecutable(t, runner, "runner")
				return Dependencies{Catalog: modelfixture.Catalog(t, cwd, nil), RunnerExecutable: runner, InitialSupervisorExecutable: filepath.Join(bundle, "missing-supervisor")}
			},
			wantExit:   2,
			wantStatus: "unavailable",
			wantReason: "discovery_unavailable",
			wantFail:   failureview.Failure{Code: "supervisor_setup_failed", Stage: "prepare-supervisor-executables", NextAction: "stop_and_report"},
			wantError:  "Delegate could not prepare its private task supervisor.",
			forbidden:  []string{"missing-supervisor"},
		},
	})
}

// The supervisor refusals below are injected through the provider-prepare
// boundary, so their stage is prepare-provider. The real start-supervisor
// refusal is covered by TestModelsRealPrivateSupervisorMigrationRefusalIsTyped.
func TestModelsSupervisorRefusalExposesTypedFailure(t *testing.T) {
	recovery := func(reason string, cause error) error {
		return modelsFailureLeaky(&recoveryfault.PrivateRecoveryError{ReasonCode: reason, Err: cause})
	}
	runModelsFailureCases(t, []modelsFailureCase{
		{
			name:       "active work blocks migration",
			args:       modelfixture.Arguments,
			deps:       modelsFixtureDeps(recovery("active_work", pueue.ErrPrivateSupervisorMigrationBusy)),
			wantExit:   2,
			wantStatus: "blocked",
			wantReason: "supervisor_migration_blocked",
			wantFail:   failureview.Failure{Code: "supervisor_migration_blocked", ReasonCode: "active_work", Stage: "prepare-provider", NextAction: "wait_for_legacy_work"},
			wantError:  "Delegate found active work on an older private supervisor and could not migrate it safely. Wait for queued or running work before migrating.",
			forbidden:  []string{modelsFailurePrivatePath},
		},
		{
			name:       "external supervisor blocks migration",
			args:       modelfixture.Arguments,
			deps:       modelsFixtureDeps(modelsFailureLeaky(grouprecord.ErrGroupMigrationUnsupported)),
			wantExit:   2,
			wantStatus: "blocked",
			wantReason: "supervisor_migration_unsupported",
			wantFail:   failureview.Failure{Code: "supervisor_migration_unsupported", Stage: "prepare-provider", NextAction: "stop_and_report"},
			wantError:  "Delegate found an external supervisor binding that it must not stop or migrate.",
			forbidden:  []string{modelsFailurePrivatePath},
		},
		{
			name:       "pending transition requires migration",
			args:       modelfixture.Arguments,
			deps:       modelsFixtureDeps(recovery("transition_pending", queueprotocol.ErrPrivateSupervisorMigrationRequired)),
			wantExit:   2,
			wantStatus: "blocked",
			wantReason: "supervisor_upgrade_required",
			wantFail: failureview.Failure{
				Code: "supervisor_upgrade_required", ReasonCode: "transition_pending", Stage: "prepare-provider", NextAction: "run_supervisor_migrate",
				RecoveryCommand: "delegate supervisor migrate --root <same-state-root> --json",
			},
			wantError: "Delegate found supervisor state that requires safe migration before dispatch. A saved supervisor transition must finish before admission. " +
				"Inspect delegate supervisor status --json with the same root arguments. " +
				"If it reports an installation upgrade, keep its operation ID and follow that operation's reported guidance.",
			forbidden: []string{modelsFailurePrivatePath},
		},
	})
}

func TestModelsStateRootFailureNamesItsStage(t *testing.T) {
	blocker := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := supervisorfixturepaths.CanonicalTempDir(t)
	assertModelsFailure(t, modelsFailureCase{
		wantExit:   1,
		wantStatus: "failed",
		wantReason: "discovery_failed",
		wantFail:   failureview.Failure{Code: "state_root_unavailable", ReasonCode: "state_root_invalid", Stage: "resolve-state-root", NextAction: "stop_and_report"},
		wantError:  "The state root, or a folder above it, is not a directory. Check --root.",
		forbidden:  []string{blocker},
	}, modelfixture.Arguments(filepath.Join(blocker, "state"), cwd), Dependencies{Catalog: modelfixture.Catalog(t, cwd, nil)})
}

func TestModelsRealPrivateSupervisorMigrationRefusalIsTyped(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	transport := installedGenerationCandidate(t, store, active)
	deps.InitialSupervisorExecutable = transport.ClientExecutable
	stopOwnedActiveGenerationEndpoint(t, owner, active, deps.SupervisorOptions)
	if err = os.Remove(active.ClientExecutable); err != nil {
		t.Fatal(err)
	}
	cwd := supervisorfixturepaths.CanonicalTempDir(t)
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	deps.Catalog, deps.RunnerExecutable = modelfixture.Catalog(t, cwd, nil), runner

	assertModelsFailure(t, modelsFailureCase{
		wantExit:   2,
		wantStatus: "blocked",
		wantReason: "supervisor_upgrade_required",
		wantFail: failureview.Failure{
			Code: "supervisor_upgrade_required", Stage: "start-supervisor", NextAction: "run_supervisor_migrate",
			RecoveryCommand: "delegate supervisor migrate --root <same-state-root> --json",
		},
		wantError: "Delegate found supervisor state that requires safe migration before dispatch.",
		forbidden: []string{store.Root, active.ConfigPath},
	}, modelfixture.Arguments(store.Root, cwd), deps)
}

// assertModelsFailure checks the whole public contract of one failed models
// command in JSON and human form.
func assertModelsFailure(t *testing.T, want modelsFailureCase, args []string, deps Dependencies) {
	t.Helper()
	response, jsonExit, human, humanExit := runModelsPublic(t, args, deps)
	if jsonExit != want.wantExit || humanExit != want.wantExit {
		t.Fatalf("exit json=%d human=%d, want %d: %+v", jsonExit, humanExit, want.wantExit, response)
	}
	if response.Status != want.wantStatus || response.ReasonCode != want.wantReason || response.Complete || len(response.Models) != 0 || response.Source != "none" {
		t.Fatalf("catalog changed: %+v", response.ModelCatalog)
	}
	if response.Failure == nil || *response.Failure != want.wantFail {
		t.Fatalf("failure = %+v, want %+v", response.Failure, want.wantFail)
	}
	if response.Error != want.wantError {
		t.Fatalf("error = %q, want %q", response.Error, want.wantError)
	}
	assertModelsFailureHuman(t, want, response.Provider, human)
	for _, secret := range want.forbidden {
		if strings.Contains(human, secret) || strings.Contains(response.Error, secret) {
			t.Fatalf("public output exposed %q:\n%s", secret, human)
		}
	}
}

func assertModelsFailureHuman(t *testing.T, want modelsFailureCase, provider, human string) {
	t.Helper()
	failure := want.wantFail
	for _, line := range []string{
		fmt.Sprintf("%s: %s (%s)\n", provider, want.wantStatus, want.wantReason),
		fmt.Sprintf("failure: %s (stage: %s, next action: %s)\n", failure.Code, failure.Stage, failure.NextAction),
		fmt.Sprintf("error: %s\n", want.wantError),
		"Harness effort choices: unknown (model compatibility may vary)\n",
	} {
		if !strings.Contains(human, line) {
			t.Fatalf("human output lacks %q:\n%s", line, human)
		}
	}
	if (failure.ReasonCode != "") != strings.Contains(human, "reason: "+failure.ReasonCode+"\n") {
		t.Fatalf("human reason line disagrees with %q:\n%s", failure.ReasonCode, human)
	}
	if (failure.RecoveryCommand != "") != strings.Contains(human, "recovery: "+failure.RecoveryCommand+"\n") {
		t.Fatalf("human recovery line disagrees with %q:\n%s", failure.RecoveryCommand, human)
	}
}

// runModelsPublic runs the public models command in both output forms and
// returns the decoded JSON response with the raw human output.
func runModelsPublic(t *testing.T, args []string, deps Dependencies) (jsonResponse modeldiscovery.Response, jsonCode int, human string, humanCode int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	jsonCode = Run(append(append([]string{}, args...), "--json"), &stdout, &stderr, deps)
	if stderr.Len() != 0 {
		t.Fatalf("json models wrote stderr: %q", stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &jsonResponse); err != nil {
		t.Fatalf("non-JSON response: %s (%v)", stdout.String(), err)
	}
	if bytes.Contains(stdout.Bytes(), []byte(modelfixture.Canary)) {
		t.Fatalf("json response leaked the canary: %s", stdout.String())
	}
	stdout.Reset()
	humanCode = Run(args, &stdout, &stderr, deps)
	if stderr.Len() != 0 {
		t.Fatalf("human models wrote stderr: %q", stderr.String())
	}
	if bytes.Contains(stdout.Bytes(), []byte(modelfixture.Canary)) {
		t.Fatalf("human response leaked the canary: %s", stdout.String())
	}
	return jsonResponse, jsonCode, stdout.String(), humanCode
}
