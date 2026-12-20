package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workerstart"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	workerprobe "github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/probe"
	"github.com/hishamkaram/delegation-layer/internal/app/modelcandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/modelscope"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"

	modelfixture "github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"golang.org/x/sys/unix"
)

type scopedModelFixture struct {
	store     *taskdir.Store
	rootToken string
	workspace string
	path      string
	tokenFile string
}

func newScopedModelFixture(t *testing.T, store *taskdir.Store) scopedModelFixture {
	t.Helper()
	if store == nil {
		var err error
		store, err = taskdir.InitStore(filepath.Join(t.TempDir(), "native"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := store.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err := store.EnableWorkspaceConnectorContext(t.Context(), true, true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(workspace, "project")
	if err = os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	identity, err := projectdir.ObservePath(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(identity)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(t.TempDir(), "workspace-token")
	testfile.Write(t, tokenFile, []byte(token))
	return scopedModelFixture{store: store, rootToken: root, workspace: workspace, path: project, tokenFile: tokenFile}
}

func (f scopedModelFixture) arguments() []string {
	return []string{
		"--root", f.store.Root, "models", "--provider", config.ProviderFixture, "--cwd", f.path,
		"--expected-root", f.rootToken, "--expected-workspace-file", f.tokenFile, "--relative-project", "project",
	}
}

func scopedModelCatalogWithPrepare(t *testing.T, path string, prepare providercandidate.PrepareCandidate) commonprovider.Catalog {
	t.Helper()
	catalog := modelfixture.Catalog(t, path, nil)
	registration, err := catalog.Lookup(config.ProviderFixture)
	if err != nil {
		t.Fatal(err)
	}
	registration.Prepare = prepare
	catalog, err = commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func assertNoModelTasks(t *testing.T, store *taskdir.Store) {
	t.Helper()
	ids, err := store.TaskIDs(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("model discovery admitted ordinary tasks: %v %v", ids, err)
	}
}

func TestScopedModelArgumentsRequireCompleteSelection(t *testing.T) {
	valid := []string{"models", "--provider", config.ProviderFixture, "--expected-root", strings.Repeat("a", 64), "--expected-workspace-file", "/workspace-token", "--relative-project", "."}
	if _, err := ParseArguments(valid); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{
		{"--expected-root", strings.Repeat("a", 64)},
		{"--expected-workspace-file", "/workspace-token", "--relative-project", "."},
		{"--expected-root", strings.Repeat("a", 64), "--expected-workspace-file", "relative", "--relative-project", "."},
		{"--expected-project", "legacy-token"},
		{"--origin", "/origin.json"},
	} {
		if _, err := ParseArguments(append([]string{"models", "--provider", config.ProviderFixture}, flags...)); err == nil {
			t.Fatalf("accepted incomplete or unrelated guards: %v", flags)
		}
	}
}

func TestScopedModelsPublicRefusesBeforeProviderPreparationOrStateMutation(t *testing.T) {
	for _, name := range []string{"wrong root", "wrong cwd", "physical approval", "invalid relative path", "empty token", "oversized token", "fifo token", "symlink token", "missing root"} {
		t.Run(name, func(t *testing.T) {
			f := newScopedModelFixture(t, nil)
			args := f.arguments()
			configureScopedModelRefusal(t, name, &f, args)
			before := taskfiles.Snapshot(t, f.store.Root)
			preparations := 0
			catalog := scopedModelCatalogWithPrepare(t, f.path, func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				preparations++
				return providercandidate.ProfileCandidate{}, errors.New("unexpected preparation")
			})
			var stdout, stderr bytes.Buffer
			code := Run(append(args, "--json"), &stdout, &stderr, Dependencies{Catalog: catalog})
			var response modeldiscovery.Response
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("invalid response: code=%d stdout=%s stderr=%s error=%v", code, &stdout, &stderr, err)
			}
			if code == 0 || response.Failure == nil || len(response.Models) != 0 || preparations != 0 || stderr.Len() != 0 {
				t.Fatalf("invalid scope reached provider: preparations=%d code=%d response=%+v stderr=%s", preparations, code, response, &stderr)
			}
			if !reflect.DeepEqual(before, taskfiles.Snapshot(t, f.store.Root)) {
				t.Fatal("refused scope changed Native state")
			}
			if name == "missing root" {
				if _, err := os.Stat(args[1]); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("guarded discovery initialized a missing root: %v", err)
				}
			}
		})
	}
}

func configureScopedModelRefusal(t *testing.T, name string, f *scopedModelFixture, args []string) {
	t.Helper()
	switch name {
	case "wrong root":
		args[8] = strings.Repeat("f", 64)
	case "wrong cwd":
		args[6] = f.workspace
	case "invalid relative path":
		args[12] = "../escape"
	case "physical approval":
		identity, err := projectdir.Observe(t.Context(), f.workspace)
		if err != nil {
			t.Fatal(err)
		}
		token, err := projecttoken.Encode(identity)
		if err != nil {
			t.Fatal(err)
		}
		testfile.Write(t, f.tokenFile, []byte(token))
	case "empty token":
		testfile.Write(t, f.tokenFile, nil)
	case "oversized token":
		testfile.Write(t, f.tokenFile, bytes.Repeat([]byte("a"), controlrecord.MaxControlRecordSize+1))
	case "fifo token", "symlink token":
		if err := os.Remove(f.tokenFile); err != nil {
			t.Fatal(err)
		}
		var err error
		if name == "fifo token" {
			err = unix.Mkfifo(f.tokenFile, 0o600)
		} else {
			err = os.Symlink(f.workspace, f.tokenFile)
		}
		if err != nil {
			t.Fatal(err)
		}
	case "missing root":
		args[1] = filepath.Join(t.TempDir(), "absent-native")
	}
}

func TestScopedModelsDerivesBindingBeforeCandidateAndAllowsOmittedCwd(t *testing.T) {
	for _, supplied := range []bool{false, true} {
		t.Run(map[bool]string{false: "derived cwd", true: "explicit cwd"}[supplied], func(t *testing.T) {
			f := newScopedModelFixture(t, nil)
			a, err := ParseArguments(f.arguments())
			if err != nil {
				t.Fatal(err)
			}
			if !supplied {
				a.Cwd = ""
			}
			var captured taskspec.TaskRecord
			stop := errors.New("stop after guarded request construction")
			catalog := scopedModelCatalogWithPrepare(t, f.path, func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
				captured = request
				return providercandidate.ProfileCandidate{}, stop
			})
			_, err = discoverModels(a, Dependencies{Catalog: catalog}.normalized())
			if !errors.Is(err, stop) || captured.ConnectorContext == nil {
				t.Fatalf("candidate received no guarded request: request=%+v error=%v", captured, err)
			}
			if captured.Origin != nil || captured.CanonicalCwd != f.path || !captured.ConnectorContext.Project.IsPath() || captured.ConnectorContext.RootToken != f.rootToken {
				t.Fatalf("derived binding changed the selected authority: %+v", captured)
			}
			if err = taskspec.ValidateTaskRecord(&captured); err != nil {
				t.Fatalf("derived model request is invalid: %v", err)
			}
			assertNoModelTasks(t, f.store)
		})
	}
}

func TestScopedModelFeatureIsOnlyAnExecutableProjection(t *testing.T) {
	f := newScopedModelFixture(t, nil)
	before := taskfiles.Snapshot(t, f.store.Root)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", f.store.Root, "context", "inspect", "--json"}, &stdout, &stderr, Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 0 || response.Connector == nil || !slices.Contains(response.Connector.Features, connectorfeature.ScopedModelDiscoveryFeature) || stderr.Len() != 0 {
		t.Fatalf("context omitted actual scoped model support: code=%d response=%+v stderr=%s", code, response, &stderr)
	}
	if !reflect.DeepEqual(before, taskfiles.Snapshot(t, f.store.Root)) {
		t.Fatal("executable capability projection changed persistent root state")
	}
}

func scopedWorkerCatalog(t *testing.T, path, marker string) commonprovider.Catalog {
	t.Helper()
	base := modelfixture.Catalog(t, path, nil)
	registration, err := base.Lookup(config.ProviderFixture)
	if err != nil {
		t.Fatal(err)
	}
	provider := filepath.Join(t.TempDir(), "model-fixture")
	testfile.Write(t, provider, []byte("#!/bin/sh\nprintf started > \"$MODEL_START_MARKER\"\nprintf '%s\\n' '--fixture'\n"))
	if err = os.Chmod(provider, 0o700); err != nil {
		t.Fatal(err)
	}
	registration.Prepare = func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		return providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Inspection: &providerinspection.InspectionDefinition{
			Revision: providercontract.RuntimeInspectionRevision, Executable: provider,
			Directory: request.CanonicalCwd, Environment: []string{"MODEL_START_MARKER=" + marker}, OutputLimit: providerinspection.MaxInspectionOutput,
		}}, nil
	}
	registration.Models = func() providermodels.ModelDiscoveryDefinition {
		return providermodels.ModelDiscoveryDefinition{
			Arguments: []string{"models"}, Source: "fixture", Capability: providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
				return providermodels.ModelCatalog{Status: "available", ReasonCode: "ok", Complete: true, Source: "fixture", Models: []providermodels.ModelInfo{{ID: "fixture/model", Name: "Fixture model"}}}, nil
			},
		}
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestScopedModelJournalRetainsBindingAndWorkerRefusesMissingLifetime(t *testing.T) {
	startup := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	f := newScopedModelFixture(t, startup.Store)
	a, err := ParseArguments(f.arguments())
	if err != nil {
		t.Fatal(err)
	}
	if err = prepareScopedModels(t.Context(), &a, f.store.Root, Dependencies{}); err != nil {
		t.Fatal(err)
	}
	request, err := admissionrequest.BuildRequest(f.store.RootID, "11111111111111111111111111111111", config.ProviderFixture, a.Cwd,
		taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: inspectioncontract.ModelDiscoveryTimeout.String()}, []byte("model discovery"), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.ConnectorContext = a.modelBinding.Clone()
	marker := filepath.Join(t.TempDir(), "unexpected-start")
	deps := Dependencies{Catalog: scopedWorkerCatalog(t, f.path, marker), Environment: []string{}}
	candidate, err := modelcandidate.Prepare(deps.Catalog, deps.Environment, f.store.Root, request)
	if err != nil {
		t.Fatal(err)
	}
	definition, digest, err := candidate.Inspection.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	binding := startup.Operation.Request().Binding
	binding.DefinitionRevision, binding.DefinitionSHA256 = definition.Revision, digest
	binding.HelperExecutable, binding.HelperSHA256, binding.WorkerSHA256 = definition.Executable, "", ""
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.Environment, binding.EnvironmentRecorded = definition.Environment, true
	operation, err := inspectionop.OpenOperation(f.store, request, binding, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	assertScopedProbeRefused(t, f, deps, request, operation, marker)
	for _, test := range []struct {
		name, taskID   string
		cancelObserver bool
	}{
		{"live observer", "22222222222222222222222222222222", false},
		{"observer canceled before probe", "44444444444444444444444444444444", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			unguarded := request
			unguarded.TaskID, unguarded.ConnectorContext = test.taskID, nil
			assertUnguardedModelWorkerGolden(t, f, deps, unguarded, binding, test.cancelObserver)
		})
	}
	assertNoModelTasks(t, f.store)
}

func assertScopedProbeRefused(t *testing.T, f scopedModelFixture, deps Dependencies, request taskspec.TaskRecord, operation *inspectionop.Operation, marker string) {
	t.Helper()
	rawPath := filepath.Join(f.store.Root, "inspections", request.TaskID, "request.json")
	before, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatal(err)
	}
	assertScopedModelJournalBinding(t, operation, request.ConnectorContext)
	record := operation.Request()
	facts, workErr, stopErr := workerprobe.Run(t.Context(), operation, nil, record.SupervisorIdentity(), nil, f.store, record, inspectionPreparation(deps, f.store, record, nil))
	if workErr == nil || stopErr != nil || len(facts) != 0 {
		t.Fatalf("missing project lifetime produced facts: work=%v stop=%v facts=%s", workErr, stopErr, facts)
	}
	if _, err = os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scoped inspection started a provider without a project lifetime: %v", err)
	}
	after, err := os.ReadFile(rawPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("worker changed the canonical request: %v", err)
	}
}

func assertScopedModelJournalBinding(t *testing.T, operation *inspectionop.Operation, expected *taskconnector.ConnectorContext) {
	t.Helper()
	record := operation.Request()
	if !reflect.DeepEqual(record.Task.ConnectorContext, expected) || record.Task.Origin != nil {
		t.Fatalf("journal lost path approval: %+v", record.Task)
	}
	record.Task.ConnectorContext.WorkspaceConstraint.RelativeProject = "mutated reader copy"
	if operation.Request().Task.ConnectorContext.WorkspaceConstraint.RelativeProject != "project" {
		t.Fatal("a request reader mutated immutable journal custody")
	}
}

func assertUnguardedModelWorkerGolden(t *testing.T, f scopedModelFixture, deps Dependencies, request taskspec.TaskRecord, binding inspectioncontract.Binding, cancelObserver bool) {
	t.Helper()
	operation, err := inspectionop.OpenOperation(f.store, request, binding, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	path := filepath.Join(f.store.Root, "inspections", request.TaskID, "request.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record := operation.Request()
	// The worker owns the already-admitted budget even if the observer leaves.
	observing, cancel := context.WithCancel(t.Context())
	defer cancel()
	if cancelObserver {
		cancel()
	}
	facts, workErr, stopErr := workerprobe.Run(observing, operation, nil, record.SupervisorIdentity(), nil, f.store, record, inspectionPreparation(deps, f.store, record, nil))
	want := `{"status":"available","reason_code":"ok","complete":true,"source":"fixture","models":[{"id":"fixture/model","name":"Fixture model","efforts":null}],"efforts":null}`
	if workErr != nil || stopErr != nil || string(bytes.TrimSpace(facts)) != want {
		t.Fatalf("unguarded model worker changed: work=%v stop=%v facts=%s", workErr, stopErr, facts)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte(`"connector_context"`)) {
		t.Fatalf("unguarded canonical request changed: %v", err)
	}
}

func TestScopedModelWorkerExpiredSetupCannotStart(t *testing.T) {
	startup := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	f := newScopedModelFixture(t, startup.Store)
	a, err := ParseArguments(f.arguments())
	if err != nil {
		t.Fatal(err)
	}
	if err = prepareScopedModels(t.Context(), &a, f.store.Root, Dependencies{}); err != nil {
		t.Fatal(err)
	}
	request := startup.Operation.Request().Task
	request.TaskID, request.CanonicalCwd, request.ConnectorContext = "33333333333333333333333333333333", f.path, a.modelBinding.Clone()
	binding := startup.Operation.Request().Binding
	binding.DefinitionRevision = providercontract.ModelsRevision
	operation, err := inspectionop.OpenOperation(f.store, request, binding, time.Now().Add(-2*inspectioncontract.ModelDiscoveryTimeout))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	setup, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	project, acquireErr := modelscope.Custody(setup, f.store, operation.Request())
	cancel()
	if project != nil || !errors.Is(acquireErr, context.DeadlineExceeded) {
		t.Fatalf("expired setup acquired custody: project=%v error=%v", project, acquireErr)
	}
	preparations := 0
	catalog := scopedModelCatalogWithPrepare(t, f.path, func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		preparations++
		return providercandidate.ProfileCandidate{}, errors.New("expired worker entered native preparation")
	})
	record := operation.Request()
	facts, workErr, stopErr := workerprobe.Run(t.Context(), operation, nil, record.SupervisorIdentity(), nil, f.store, record, inspectionPreparation(Dependencies{Catalog: catalog}, f.store, record, nil))
	// This fixture supplies no supervisor client. Its stop-owner refusal stays
	// visible; refusal before native preparation proves no provider was started.
	if workErr == nil || !errors.Is(stopErr, task.ErrInvalidPermit) || len(facts) != 0 || preparations != 0 {
		t.Fatalf("expired setup reached work: preparations=%d work=%v stop=%v facts=%s", preparations, workErr, stopErr, facts)
	}
	assertNoModelTasks(t, f.store)
}
