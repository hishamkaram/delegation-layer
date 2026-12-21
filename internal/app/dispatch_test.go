package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	admissionworkspaceruntime "github.com/hishamkaram/delegation-layer/internal/admission/workspaceruntime"
	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	taskdispatchscope "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	tasksuccessorbind "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func TestDispatchWorkflowMissingStorePortRefusesBeforeState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	request := taskdispatchrequest.DispatchRequest{Root: root, Cwd: t.TempDir(), BriefBytes: []byte("brief"), Config: taskrequest.TaskConfig{Budget: "1m"}}
	result := tasklifecycle.Dispatch(request, taskdispatchscope.DispatchOptions{})
	if !errors.Is(result.Err(), task.ErrEvidenceFault) || result.Phase != dispatchresult.DispatchOpenState {
		t.Fatalf("missing store owner did not stop dispatch: %+v", result)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing store owner created state: %v", err)
	}
}

func TestContinuationMissingProfilePortRetainsPreparedJournal(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	before, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	admissionprofilefixture.RequireAppTest(t, err)
	options := dispatchOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}, true)
	options.ContinuationProfiles = nil
	_, _, err = tasksuccessorbind.ContinuationOptionsForTask(store, options, req.TaskID)
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("missing profile owner did not stop continuation: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	admissionprofilefixture.RequireAppTest(t, err)
	if string(before) != string(after) {
		t.Fatal("missing profile owner changed prepared evidence")
	}
	if _, err = td.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("missing profile owner created submission authority: %v", err)
	}
}

func TestDispatchWorkflowClosesRealStoreAfterCandidateRefusal(t *testing.T) {
	temporary, err := filepath.EvalSymlinks(t.TempDir())
	admissionprofilefixture.RequireAppTest(t, err)
	fixture := preflightcase.Fixture{Root: filepath.Join(temporary, "state"), Cwd: t.TempDir(), PrepareFault: providercontract.ErrAuthenticationBlocked}
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: preflightcase.Catalog(t, fixture.Candidate), Environment: os.Environ()}
	options := dispatchOptions(deps, false)
	var opened *taskdir.Store
	options.OpenStore = func(root string, create bool) (*taskdir.Store, error) {
		if root != fixture.Root || !create {
			t.Fatalf("wrong store boundary: %q/%t", root, create)
		}
		var err error
		opened, err = openStore(root, deps.storeDependencies(), create)
		return opened, err
	}
	request := taskdispatchrequest.DispatchRequest{Root: fixture.Root, Cwd: fixture.Cwd, Provider: "fixture:preflight", BriefBytes: []byte("brief"), Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}
	observed := tasklifecycle.Dispatch(request, options)
	if opened == nil {
		t.Fatal("dispatch never opened real store")
	}
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, opened.Close()) })
	result := dispatchCommandResult(observed)
	if result.code != 2 || result.response.Status != capabilityview.PreflightBlocked || result.response.TaskRecord != "not_created" || !errors.Is(result.err, fixture.PrepareFault) || fixture.Prepared() != 1 {
		t.Fatalf("candidate refusal changed dispatch evidence: %+v, calls=%d", result, fixture.Prepared())
	}
	if err := opened.ProbeFilesystemSupport(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("workflow retained its store after refusal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.Root, "tasks", observed.TaskID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("candidate refusal created ordinary task: %v", err)
	}
}

func TestContinuationProfilesPreserveInjectedCurrentAndHistoricalCatalog(t *testing.T) {
	for _, injected := range []bool{false, true} {
		t.Run(map[bool]string{false: "historical", true: "injected current"}[injected], func(t *testing.T) {
			customFault, historicalFault := errors.New("custom current"), errors.New("recorded contract")
			customCalls, historicalCalls := 0, 0
			current := func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				customCalls++
				return providercandidate.ProfileCandidate{}, customFault
			}
			catalog := continuationProfilePortCatalog(t, current, func(taskspec.TaskRecord, metarecord.MetaRecord, []string) (providercandidate.ProfileCandidate, error) {
				historicalCalls++
				return providercandidate.ProfileCandidate{}, historicalFault
			})
			deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog}
			if injected {
				deps.PrepareCandidate = current
			}
			root, cwd := t.TempDir(), t.TempDir()
			req, err := admissionrequest.BuildRequest(strings.Repeat("a", 32), strings.Repeat("b", 32), "fixture:preflight", cwd, taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}, []byte("brief"), nil)
			admissionprofilefixture.RequireAppTest(t, err)
			profiles := dispatchOptions(deps, true).ContinuationProfiles(metarecord.MetaRecord{}, os.Environ())
			_, err = profiles.Prepare(root, req)
			want, calls := historicalFault, historicalCalls
			if injected {
				want, calls = customFault, customCalls
			}
			if !errors.Is(err, want) || calls != 1 || customCalls+historicalCalls != 1 {
				t.Fatalf("wrong continuation factory: %v, current/history=%d/%d", err, customCalls, historicalCalls)
			}
		})
	}
}

func continuationProfilePortCatalog(t *testing.T, current providercandidate.PrepareCandidate, historical providercandidate.PrepareExistingCandidate) commonprovider.Catalog {
	t.Helper()
	description := preflightcase.Catalog(t, current).Descriptions()[0]
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{Description: description, Prepare: current, PrepareExisting: historical, Interpreters: []predicate.Interpreter{preflightcase.Reject(preflightcase.Predicate(description.ID))}})
	admissionprofilefixture.RequireAppTest(t, err)
	return catalog
}

func TestWorkspaceRuntimeConstructorSealsConfigurationAndPreservesStage(t *testing.T) {
	configuration := supervisorconfiguration.AdmissionOptions{
		RunnerExecutable:  "relative-runner",
		InitialExecutable: filepath.Join(t.TempDir(), "missing-installation", "pueue"),
	}
	var runtime workspacesubmission.OperationRuntime = admissionworkspaceruntime.NewWorkspaceRuntime(configuration)
	configuration.RunnerExecutable = filepath.Join(t.TempDir(), "later-runner")
	if _, err := runtime.ManagedRunner(); !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("runtime reread replaced configuration: %v", err)
	}
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	runner, client, err := runtime.PrepareManaged(context.Background(), store, applaunch.Executable(t))
	var stage *failure.StageError
	if runner != "" || client != nil || !errors.Is(err, queueprotocol.ErrConfiguration) || !errors.Is(err, os.ErrNotExist) || !errors.As(err, &stage) || stage.Stage() != "prepare-supervisor-executables" {
		t.Fatalf("runtime changed canonical preparation failure: %q/%v/%v", runner, client, err)
	}
}

func TestDispatchProjectionRetainsPrimaryStatusThroughEveryClosure(t *testing.T) {
	primary := errors.New("profile refused")
	restore := providercontract.ErrAuthenticationBlocked
	observed := dispatchresult.DispatchResult{Record: dispatchresult.RecordAbsent, Phase: dispatchresult.DispatchProviderSelection, Failure: primary, Workspace: &workspaceadmission.AdmissionFinish{AbortError: restore, DescriptionError: errors.New("describe"), CloseError: errors.New("lease close")}, StoreCloseError: errors.New("store close")}
	result := dispatchCommandResult(observed)
	if result.code != 1 || result.response.Status == capabilityview.PreflightBlocked || result.err.Error() != observed.Err().Error() {
		t.Fatalf("late closure changed primary status or error order: %+v", result)
	}
	if result.err.Error() != "profile refused\n"+restore.Error()+"\ndescribe\nlease close\nstore close" {
		t.Fatalf("closure order changed: %v", result.err)
	}
}

func TestContinuePreDispatchFailureHasSpecificRecoveryEnvelope(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	result := continueTask(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: strings.Repeat("a", 32)}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if result.err == nil {
		t.Fatal("continuation unexpectedly loaded a predecessor from an empty root")
	}

	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.TaskRecord != "not_created" || decoded.Failure == nil ||
		decoded.Failure.Code != "continuation_unavailable" ||
		decoded.Failure.Stage != "load-predecessor" ||
		decoded.Failure.NextAction != "stop_and_report" {
		t.Fatalf("pre-dispatch continuation failure lost its recovery stage: %+v", decoded)
	}
}
