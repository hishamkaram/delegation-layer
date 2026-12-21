package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressureexpect"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskentries"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func freshPiDispatchArguments(fixture *interactivePiResumeFixture) Arguments {
	return Arguments{Values: commandinput.Values{Root: fixture.root, Provider: picontract.Provider, Cwd: fixture.workspace, BriefBytes: []byte("fresh resource-checked Pi task"), PueueConfig: fixture.supervisor.Binding().ConfigPath, Runner: fixture.runner, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m", Interactive: true}}}
}

func newResourcePiFixture(t *testing.T, continueCommand bool, resources *pressure.Checker) *interactivePiResumeFixture {
	t.Helper()
	fixture := newInteractivePiResumeFixture(t, interactivePiResumeTestCase{name: "resource admission", continueCommand: continueCommand}, errors.New("unused"))
	fixture.deps.ResourceChecker = resources
	return fixture
}

func TestFreshDispatchProjectsResourceStatusWithoutChangingAdmission(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		initial  func() resourceadmission.Assessment
		status   string
		warnings []string
	}{
		{name: "clear", initial: pressure.ClearNow, status: resourceview.Clear},
		{name: "unknown", initial: pressure.Unknown, status: resourceview.Unknown, warnings: []string{resourceview.ObservationUnavailable + "/host_cpu/deadline", resourceview.Advisory + "/cgroup_memory/memory_high_headroom_low"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{testCase.initial}})
			fixture := newResourcePiFixture(t, false, resources)
			result := dispatch(freshPiDispatchArguments(fixture), fixture.deps.normalized())
			if result.code != 0 || result.err != nil || result.response.TaskRecord != "created" || result.response.Admission != task.AdmissionAdmitted.String() {
				t.Fatalf("%s resource status changed admission: %+v", testCase.name, result)
			}
			assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
			if !resources.SampledOnceBeforeRefresh() {
				t.Fatalf("fresh dispatch call order = %v, want one check before the freshness scope", resources.Order())
			}
			response := publicjson.RoundTrip(t, "dispatch", result.response, result.err)
			if response.Failure != nil || response.Error != "" || response.ResourceAdmission == nil || response.ResourceAdmission.Status != testCase.status {
				t.Fatalf("resource metadata changed the result: %+v", response)
			}
			var warnings []string
			for _, warning := range response.ResourceAdmission.Warnings {
				warnings = append(warnings, warning.Code+"/"+warning.Metric+"/"+warning.ReasonCode)
			}
			if strings.Join(warnings, ",") != strings.Join(testCase.warnings, ",") {
				t.Fatalf("warnings = %v, want %v", warnings, testCase.warnings)
			}
		})
	}
}

func TestContinueSharesOneResourceCheckWithItsDispatch(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.Unknown}})
	fixture := newResourcePiFixture(t, true, resources)
	result := dispatchInteractivePiResume(fixture)
	if result.code != 0 || result.err != nil || result.response.TaskRecord != "created" {
		t.Fatalf("continue with unknown resources was not admitted: %+v", result)
	}
	if !resources.SampledOnceBeforeRefresh() {
		t.Fatalf("continue call order = %v, want its initial check shared with its dispatch", resources.Order())
	}
	if resource := result.response.ResourceAdmission; resource == nil || resource.Status != resourceview.Unknown {
		t.Fatalf("continue lost its resource metadata: %+v", resource)
	}
}

func TestLocalAdmissionGuardOverridesReachNativeChecker(t *testing.T) {
	for _, command := range []string{"dispatch", "continue"} {
		t.Run(command, func(t *testing.T) {
			fixture := newResourcePiFixture(t, command == "continue", pressure.New(t, pressure.Script{}))
			fixture.deps.ResourceChecker = nil
			policy := resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}
			arguments := freshPiDispatchArguments(fixture)
			arguments.ResourceGuards = policy
			var result commandResult
			if command == "continue" {
				arguments = Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.predecessorID, PueueConfig: fixture.supervisor.Binding().ConfigPath, Runner: fixture.runner, ResourceGuards: policy, Config: taskrequest.TaskConfig{Interactive: true, Budget: "1m"}}}
				result = continueTask(arguments, fixture.deps)
			} else {
				result = dispatch(arguments, fixture.deps.normalized())
			}
			if result.err != nil || result.code != 0 || result.response.TaskRecord != "created" {
				t.Fatalf("%s admission failed: %+v", command, result)
			}
			resource := publicjson.RoundTrip(t, command, result.response, result.err).ResourceAdmission
			if resource == nil || resource.Status != resourceview.Clear || strings.Join(resource.DisabledGuards, ",") != "cpu,memory" {
				t.Fatalf("%s lost explicit native guard selection: %+v", command, resource)
			}
		})
	}
}

func TestContinuePressureRefusesBeforeSuccessorWork(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.Memory}})
	fixture := newResourcePiFixture(t, true, resources)
	result := dispatchInteractivePiResume(fixture)
	if result.code != 1 || !errors.Is(result.err, taskresourcepressure.ErrResourcePressure) {
		t.Fatalf("continue under pressure = %+v", result)
	}
	if len(fixture.candidateSessionRoots) != 0 {
		t.Fatalf("continue under pressure prepared provider candidates: %v", fixture.candidateSessionRoots)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
	if entries := taskentries.List(t, fixture.root); len(entries) != 1 || entries[0] != fixture.predecessorID {
		t.Fatalf("continue under pressure changed task entries: %v", entries)
	}
	pressureexpect.Memory(t, publicjson.RoundTrip(t, "continue", result.response, result.err), "not_created", "retry_later", 30)
}

func TestFreshDispatchLateResourceRefreshRefusesBeforeTaskRecord(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		initial func() resourceadmission.Assessment
		scope   resourceadmission.Scope
	}{
		{name: "stale assessment", initial: pressure.ClearStale},
		{name: "changed execution target", initial: pressure.ClearNow, scope: resourceadmission.Scope{TargetIdentity: "supervisor:1:changed"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resources := pressure.New(t, pressure.Script{Scope: testCase.scope, Assessments: []func() resourceadmission.Assessment{testCase.initial, pressure.Memory}})
			fixture := newResourcePiFixture(t, false, resources)
			result := dispatch(freshPiDispatchArguments(fixture), fixture.deps.normalized())
			if result.code != 1 || result.response.TaskRecord != "not_created" {
				t.Fatalf("late refusal = %+v", result)
			}
			if checks, scopes := resources.Calls(); checks != 2 || scopes != 1 {
				t.Fatalf("late refusal checks=%d scopes=%d, want an initial and a refreshed check", checks, scopes)
			}
			// Provider preparation and inspection already ran; the refusal
			// precedes only the task record, capture and submission.
			if len(fixture.candidateSessionRoots) == 0 {
				t.Fatal("late refusal did not reach provider preparation")
			}
			assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
			if entries := taskentries.List(t, fixture.root); len(entries) != 1 || entries[0] != fixture.predecessorID {
				t.Fatalf("late refusal created a task entry: %v", entries)
			}
			pressureexpect.Memory(t, publicjson.RoundTrip(t, "dispatch", result.response, result.err), "not_created", "retry_later", 30)
		})
	}
}

// An explicit task ID that becomes present while its fresh admission is
// prepared belongs to existing-task recovery: the late refresh reads no
// resource metric and the present entry is preserved.
func TestFreshDispatchEntryThatAppearsTakesNoResourceRefresh(t *testing.T) {
	id := strings.Repeat("9", 32)
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.ClearStale}})
	fixture := newResourcePiFixture(t, false, resources)
	accepted := filepath.Join(fixture.root, "tasks", id, "accepted")
	resources.OnCheck(func() {
		if err := os.MkdirAll(filepath.Dir(accepted), 0o700); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(accepted, []byte("work"), 0o600); err != nil {
			t.Error(err)
		}
	})
	arguments := freshPiDispatchArguments(fixture)
	arguments.TaskID = id
	result := dispatch(arguments, fixture.deps.normalized())
	if checks, scopes := resources.Calls(); checks != 1 || scopes != 0 {
		t.Fatalf("present entry took resource reads: checks=%d scopes=%d result=%+v", checks, scopes, result)
	}
	if errors.Is(result.err, taskresourcepressure.ErrResourcePressure) || result.response.ResourceAdmission == nil {
		t.Fatalf("present entry result = %+v", result)
	}
	if data, err := os.ReadFile(accepted); err != nil || string(data) != "work" {
		t.Fatalf("present entry changed: %q %v", data, err)
	}
}

func newEarlyResourceDispatch(t *testing.T, resources *pressure.Checker) (preflightcase.Fixture, Dependencies, []string) {
	t.Helper()
	fixture := preflightcase.Fixture{Root: filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"), Cwd: supervisorfixturepaths.CanonicalTempDir(t)}
	brief := filepath.Join(fixture.Cwd, "brief.md")
	testfile.Write(t, brief, []byte("must not be prepared under resource pressure"))
	deps := Dependencies{ResourceChecker: resources, Environment: os.Environ()}
	args := []string{
		"--root", fixture.Root, "dispatch", "--provider", "fixture:preflight", "--cwd", fixture.Cwd, "--brief", brief,
		"--isolation", "git-worktree", "--permission", "read-only", "--budget", "1m",
	}
	return fixture, deps, args
}

func assertNoManagedWorkspace(t *testing.T, root string, deps Dependencies) {
	t.Helper()
	store, err := openStore(root, deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if ids, idsErr := workspaceresource.ResourceIDs(t.Context(), store); idsErr != nil || len(ids) != 0 {
		t.Fatalf("pressure prepared a managed workspace: ids=%v err=%v", ids, idsErr)
	}
}

func TestFreshDispatchPressureRefusesBeforeWorkspaceAndProvider(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		extra      []string
		taskRecord string
		nextAction string
		retryAfter int
	}{
		{name: "generated id", taskRecord: "not_created", nextAction: "retry_later", retryAfter: 30},
		{name: "explicit id", extra: []string{"--id", strings.Repeat("f", 32)}, taskRecord: "unknown", nextAction: "stop_and_report"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.Memory}})
			fixture, deps, args := newEarlyResourceDispatch(t, resources)
			deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
			var stdout, stderr bytes.Buffer
			code := Run(append(append(args, testCase.extra...), "--json"), &stdout, &stderr, deps)
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("decode: %v stdout=%s stderr=%s", err, &stdout, &stderr)
			}
			if code != 1 || fixture.Prepared() != 0 {
				t.Fatalf("pressure exit=%d prepare=%d response=%s", code, fixture.Prepared(), &stdout)
			}
			pressureexpect.Memory(t, response, testCase.taskRecord, testCase.nextAction, testCase.retryAfter)
			if entries := taskentries.List(t, fixture.Root); len(entries) != 0 {
				t.Fatalf("pressure created task entries: %v", entries)
			}
			assertNoManagedWorkspace(t, fixture.Root, deps)
		})
	}
}

func TestHumanResourcePressureNamesResourceCause(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.Memory}})
	fixture, deps, args := newEarlyResourceDispatch(t, resources)
	deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
	var stdout, stderr bytes.Buffer
	if code := Run(args, &stdout, &stderr, deps); code != 1 {
		t.Fatalf("human pressure exit=%d stdout=%q stderr=%q", code, &stdout, &stderr)
	}
	if !strings.Contains(stdout.String(), "resource_admission=pressure\n") {
		t.Fatalf("human output lacks resource status: %q", stdout.String())
	}
	if want := "Delegate refused new work because resource pressure was confirmed. Pressure: host_memory (critical)."; !strings.Contains(stderr.String(), want) || strings.Contains(stderr.String(), "supervisor") {
		t.Fatalf("human error = %q, want %q", stderr.String(), want)
	}
}

func TestResourcePressureJoinedFaultLosesRetryGuidance(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.Memory}})
	fixture, deps, args := newEarlyResourceDispatch(t, resources)
	deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
	parsed, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	refused := dispatch(parsed, deps.normalized())
	wrapped := refused
	wrapped.err = errors.Join(refused.err)
	pressureexpect.Memory(t, publicjson.RoundTrip(t, "dispatch", wrapped.response, wrapped.err), "not_created", "retry_later", 30)

	closeFault := errors.New("store close failed")
	joined := refused
	mergeCommandClose(&joined, func() error { return closeFault })
	response := publicjson.RoundTrip(t, "dispatch", joined.response, joined.err)
	if !errors.Is(joined.err, closeFault) || joined.code != 1 {
		t.Fatalf("close fault lost its identity: %+v", joined)
	}
	if response.Failure == nil || response.Failure.Code == "resource_pressure" || response.Failure.NextAction != "stop_and_report" || response.Failure.RetryAfterSeconds != 0 {
		t.Fatalf("joined close fault kept resource retry guidance: %+v", response.Failure)
	}
	if response.ResourceAdmission == nil || response.ResourceAdmission.Status != resourceview.Pressure {
		t.Fatalf("joined close fault dropped the observation: %+v", response.ResourceAdmission)
	}
}

func TestResourceCheckerCancellationKeepsCallerError(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Err: context.Canceled})
	fixture, deps, args := newEarlyResourceDispatch(t, resources)
	deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
	parsed, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	result := dispatch(parsed, deps.normalized())
	if result.code != 1 || !errors.Is(result.err, context.Canceled) || fixture.Prepared() != 0 {
		t.Fatalf("checker cancellation = %+v prepare=%d", result, fixture.Prepared())
	}
	response := publicjson.RoundTrip(t, "dispatch", result.response, result.err)
	if response.Failure == nil || response.Failure.Code == "resource_pressure" || response.Failure.Stage != "check-resources" ||
		response.Failure.NextAction != "stop_and_report" || response.Failure.RetryAfterSeconds != 0 || response.ResourceAdmission != nil {
		t.Fatalf("cancellation became resource guidance: failure=%+v resource=%+v", response.Failure, response.ResourceAdmission)
	}
}

// Existing tasks, recovery, observation, and static commands never sample.
func TestExistingTaskCommandsNeverCheckResources(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Forbidden: true})
	fixture := newResourcePiFixture(t, false, resources)
	for _, args := range [][]string{
		{"help"},
		{"version"},
		{"--root", fixture.root, "status", fixture.predecessorID, "--json"},
		{"--root", fixture.root, "collect", fixture.predecessorID, "--json"},
		{"--root", fixture.root, "cancel", fixture.predecessorID, "--json"},
	} {
		var stdout, stderr bytes.Buffer
		Run(args, &stdout, &stderr, fixture.deps)
	}
	replay := freshPiDispatchArguments(fixture)
	replay.TaskID = fixture.predecessorID
	result := dispatch(replay, fixture.deps.normalized())
	if result.response.ResourceAdmission != nil {
		t.Fatalf("existing-task dispatch projected a resource check: %+v", result.response.ResourceAdmission)
	}
	if checks, scopes := resources.Calls(); checks != 0 || scopes != 0 {
		t.Fatalf("existing-task commands checked resources: checks=%d scopes=%d", checks, scopes)
	}
}

func earlyCPURefusal(t *testing.T) (preflightcase.Fixture, Dependencies, commandResult) {
	t.Helper()
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.CPU}})
	fixture, deps, args := newEarlyResourceDispatch(t, resources)
	deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
	arguments, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	return fixture, deps, dispatch(arguments, deps.normalized())
}

func TestResourceCPUDiagnosticsJSONContractAndHumanCompatibility(t *testing.T) {
	const secret = "/private/cpu-secret PID=4242 TOKEN=cpu-secret"
	assessment := resourceadmission.NewAssessment(time.Unix(123456789, 0), resourceadmission.Scope{TargetIdentity: secret, Cgroup: secret}, pressure.CPUFindings())
	response := controlresponse.New("dispatch")
	_, _, refused := earlyCPURefusal(t)
	response.ResourceAdmission = resourceview.Project(&assessment, refused.err)
	data, err := responsejson.Encode(response)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	const want = `{"status":"pressure","diagnostics":{"host_cpu":{"counter_unit":"ticks","busy_threshold":0.95,"required_streak":3,"intervals":[{"elapsed_ms":1000,"busy_delta":95,"total_delta":100,"busy_fraction":0.95,"classification":"hot"},{"elapsed_ms":1002,"busy_delta":198,"total_delta":200,"busy_fraction":0.99,"classification":"hot"},{"elapsed_ms":1001,"busy_delta":297,"total_delta":300,"busy_fraction":0.99,"classification":"hot"}]}}}`
	if string(wire["resource_admission"]) != want || string(wire["schema_version"]) != "1" {
		t.Fatalf("resource contract changed: %s schema=%s", wire["resource_admission"], wire["schema_version"])
	}
	for _, forbidden := range []string{secret, "123456789", "observed_at", "TargetIdentity", "Cgroup", "NaN", "Inf"} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Errorf("response leaked %q: %s", forbidden, data)
		}
	}
	var decoded controlresponse.Envelope
	if err = json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(decoded.ResourceAdmission, response.ResourceAdmission) {
		t.Fatalf("diagnostics round trip changed values: %+v err=%v", decoded.ResourceAdmission, err)
	}
	var human bytes.Buffer
	if err = responsehuman.Write(&human, response); err != nil {
		t.Fatal(err)
	}
	withoutDiagnostics := response
	resource := *response.ResourceAdmission
	resource.Diagnostics = nil
	withoutDiagnostics.ResourceAdmission = &resource
	var plainHuman bytes.Buffer
	if err = responsehuman.Write(&plainHuman, withoutDiagnostics); err != nil {
		t.Fatal(err)
	}
	if human.String() != plainHuman.String() {
		t.Fatalf("optional JSON evidence changed human output: %q != %q", human.String(), plainHuman.String())
	}
	truncated := resourceview.Truncate(response.ResourceAdmission, 0)
	if !reflect.DeepEqual(truncated.Diagnostics, response.ResourceAdmission.Diagnostics) {
		t.Fatal("diagnostic truncation changed bounded structured evidence")
	}
	*response.ResourceAdmission.Diagnostics.HostCPU.Intervals[0].BusyDelta = 0
	if *assessment.HostCPUDiagnostics().Intervals[0].BusyDelta != 95 {
		t.Fatal("projection shared mutable evidence with its authoritative assessment")
	}
}

func TestResourceCPUDiagnosticsFollowFreshDispatchRefusalAndJoinedFault(t *testing.T) {
	fixture, deps, result := earlyCPURefusal(t)
	if result.code != 1 || fixture.Prepared() != 0 || !errors.Is(result.err, taskresourcepressure.ErrResourcePressure) {
		t.Fatalf("CPU pressure did not refuse before provider work: %+v prepare=%d", result, fixture.Prepared())
	}
	pressureexpect.CPU(t, publicjson.RoundTrip(t, "dispatch", result.response, result.err))
	if entries := taskentries.List(t, fixture.Root); len(entries) != 0 {
		t.Fatalf("CPU refusal created task records: %v", entries)
	}
	closeFault := errors.New("close secret must stay out of CPU evidence")
	assessment := pressure.CPU()
	joined := dispatchCommandResult(taskdispatchresult.DispatchResult{
		Phase: taskdispatchresult.DispatchResources, Record: taskdispatchresult.RecordAbsent,
		Resources: &assessment, Failure: result.err, StoreCloseError: closeFault,
	})
	response := publicjson.RoundTrip(t, "dispatch", joined.response, joined.err)
	if joined.code != 1 || !errors.Is(joined.err, closeFault) || response.Failure == nil ||
		response.Failure.Code == "resource_pressure" || response.Failure.NextAction != "stop_and_report" || response.Failure.RetryAfterSeconds != 0 {
		t.Fatalf("joined cleanup fault inherited CPU retry guidance: code=%d failure=%+v", joined.code, response.Failure)
	}
	if response.ResourceAdmission == nil || response.ResourceAdmission.Status != resourceview.Pressure || response.ResourceAdmission.Diagnostics != nil {
		t.Fatal("an ordinary joined failure must preserve existing metadata without new refusal diagnostics")
	}
	assertNoManagedWorkspace(t, fixture.Root, deps)
}

func TestResourceCPUDiagnosticsFollowContinueRefusal(t *testing.T) {
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.CPU}})
	fixture := newResourcePiFixture(t, true, resources)
	result := dispatchInteractivePiResume(fixture)
	assertCPURefusalWithoutSuccessor(t, fixture, "continue", result)
	if checks, scopes := resources.Calls(); checks != 1 || scopes != 0 {
		t.Fatalf("continue checks=%d scopes=%d want=1,0", checks, scopes)
	}
	if len(fixture.candidateSessionRoots) != 0 {
		t.Fatalf("refused continue prepared candidates: %v", fixture.candidateSessionRoots)
	}
}

func TestResourceCPUDiagnosticsFollowPrecreationRefresh(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		initial func() resourceadmission.Assessment
		scope   resourceadmission.Scope
	}{
		{name: "stale refresh", initial: pressure.ClearStale},
		{name: "changed target refresh", initial: pressure.ClearNow, scope: resourceadmission.Scope{TargetIdentity: "changed"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resources := pressure.New(t, pressure.Script{Scope: testCase.scope, Assessments: []func() resourceadmission.Assessment{testCase.initial, pressure.CPU}})
			fixture := newResourcePiFixture(t, false, resources)
			result := dispatch(freshPiDispatchArguments(fixture), fixture.deps.normalized())
			assertCPURefusalWithoutSuccessor(t, fixture, "dispatch", result)
			if checks, scopes := resources.Calls(); checks != 2 || scopes != 1 {
				t.Fatalf("refresh checks=%d scopes=%d want=2,1", checks, scopes)
			}
		})
	}
}

func assertCPURefusalWithoutSuccessor(t *testing.T, fixture *interactivePiResumeFixture, command string, result commandResult) {
	t.Helper()
	if result.code != 1 || !errors.Is(result.err, taskresourcepressure.ErrResourcePressure) {
		t.Fatalf("CPU pressure did not refuse: %+v", result)
	}
	pressureexpect.CPU(t, publicjson.RoundTrip(t, command, result.response, result.err))
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
	if entries := taskentries.List(t, fixture.root); len(entries) != 1 || entries[0] != fixture.predecessorID {
		t.Fatalf("CPU refusal changed predecessor or created successor: %v", entries)
	}
}
