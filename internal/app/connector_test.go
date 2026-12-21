package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfence"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type connectorFixture struct {
	connectorfixture.State
	deps Dependencies
}

func connectorDependencies() Dependencies {
	return Dependencies{PredicateRegistry: predicate.Default, Environment: []string{}}
}

func bindConnectorFixture(state *connectorfixture.State) *connectorFixture {
	return &connectorFixture{State: *state, deps: connectorDependencies()}
}

func (f *connectorFixture) public(t *testing.T, args ...string) (controlresponse.Envelope, int) {
	t.Helper()
	return f.Public(t, func(args []string, input io.Reader, stdout, stderr io.Writer) int {
		deps := f.deps
		deps.Input = input
		return Run(args, stdout, stderr, deps)
	}, args...)
}

func connectorProofFixtureResponse() controlresponse.Envelope {
	response := controlresponse.New("resolve")
	registered := true
	response.Connector = &connectorview.Response{
		ConnectorContextObservation: connectorfacts.ConnectorContextObservation{ContractVersion: 1, Features: []string{rootfeature.NamespaceAdmissionFeature}, RootToken: strings.Repeat("a", 64), ProjectToken: "fixture-context"},
		Resolution:                  "permanently_refused",
		ExecutionClosure:            &executionclosure.ConnectorExecutionClosure{Kind: executionclosure.ConnectorClosureNeverStarted, ReferenceSHA256: strings.Repeat("a", 64)},
		ExecutionClosurePending:     executionclosure.ConnectorClosureOwnerBusy,
		OriginRegistered:            &registered,
		OriginBarrier:               &connectorview.OriginBarrier{AdmissionOpen: true},
		Inventory:                   &origininventory.Page{Complete: true, CompletenessReceipt: "proof"},
	}
	response.Stop = &controlresponse.Stop{Terminated: true}
	return response
}

func assertConnectorFailureHasNoProof(t *testing.T, result commandResult) {
	t.Helper()
	connector := result.response.Connector
	if result.code == 0 || result.err == nil || connector == nil || connector.Resolution == "permanently_refused" || connector.ExecutionClosure != nil || connector.ExecutionClosurePending != "" || connector.Inventory != nil || connector.OriginBarrier != nil || connector.OriginRegistered != nil || len(connector.Features) != 0 || connector.RootToken != "" || connector.ProjectToken != "" || result.response.Stop.Terminated {
		t.Fatalf("failure retained readiness/release proof: %+v connector=%+v", result, connector)
	}
}

func TestConnectorFinalContextFailureScrubsReleaseProofs(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	guard, err := f.Store.RetainConnectorContext(t.Context(), f.RootToken, f.ProjectToken)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := commandResult{response: connectorProofFixtureResponse()}
	mergeConnectorClose(&result, func() error { return errors.Join(guard.Validate(ctx), guard.Close()) })
	assertConnectorFailureHasNoProof(t, result)
	if !errors.Is(result.err, context.Canceled) {
		t.Fatalf("lost validation error: %v", result.err)
	}
}

func TestConnectorDeferredStoreCloseFailureScrubsReleaseProofs(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	_, err := ownerlease.Acquire(t.Context(), t, f.Task.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	result := commandResult{response: connectorProofFixtureResponse()}
	closeObservationStore(&result, f.Store)
	assertConnectorFailureHasNoProof(t, result)
}

func TestConnectorMutationFailureScrubsReleaseProofs(t *testing.T) {
	failure := errors.New("final mutation identity check failed")
	result := commandOutcome(connectorfailure.Result(connectorProofFixtureResponse(), failure))
	assertConnectorFailureHasNoProof(t, result)
	if !errors.Is(result.err, failure) {
		t.Fatal("mutation failure lost")
	}
}

func TestOrdinaryResultReadHonorsFiniteDeadline(t *testing.T) {
	store, _, request := lifecyclefixture.NewAppTestTask(t, false)
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := errors.Join(input.Close(), writer.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	args := Arguments{Values: commandinput.Values{Command: "result", Root: store.Root, TaskID: request.TaskID, Connector: commandinput.ConnectorArguments{Action: "read", DescriptorFile: "-", ResultLimit: 6, ControlTimeout: 20 * time.Millisecond}}}
	result := runCommandContext(t.Context(), args, Dependencies{Environment: []string{}, Input: input}.normalized())
	if !errors.Is(result.err, context.DeadlineExceeded) || result.code == 0 || result.response.ResultRange != nil || result.response.Connector != nil || result.response.Failure != nil {
		t.Fatalf("ordinary deadline lost or became connector failure: %+v error=%v", result.response, result.err)
	}
}

func TestOrdinaryResultSaveDeadline(t *testing.T) {
	store, _, request := lifecyclefixture.NewAppTestTask(t, false)
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(input.Close(), writer.Close()); err != nil {
			t.Error(err)
		}
	})
	args := Arguments{Values: commandinput.Values{Command: "result", Root: store.Root, TaskID: request.TaskID, Connector: commandinput.ConnectorArguments{Action: "save", DescriptorFile: "-", OutputFile: filepath.Join(t.TempDir(), "answer"), ControlTimeout: 20 * time.Millisecond}}}
	result := runCommandContext(t.Context(), args, Dependencies{Environment: []string{}, Input: input}.normalized())
	if !errors.Is(result.err, context.DeadlineExceeded) || result.code != 1 || result.response.Saved != nil || result.response.Failure == nil || result.response.Failure.Code != "result_verification_timeout" {
		t.Fatalf("deadline response%+v err%v", result.response, result.err)
	}
}

func TestConnectorGuardProvesOnlyActingRefusals(t *testing.T) {
	for _, scenario := range []string{"resolve", "fence", "cancel", "reply", "steer", "collect", "missing workspace", "bad metadata"} {
		t.Run(scenario, func(t *testing.T) {
			f, args, want := connectorGuardRefusal(t, scenario)
			before := taskfiles.Snapshot(t, f.Task.Dir)
			fault := &pathproof.Fault{Scope: f.Task.Dir}
			f.Store.SetFaultInjector(fault)
			t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
			err := runConnectorGuard(t, f, args)
			f.Store.SetFaultInjector(nil)
			if args.Command == "collect" {
				if !errors.Is(err, want) || fault.Barriers.Load() != 0 {
					t.Errorf("passive collect: %v, proof count=%d", err, fault.Barriers.Load())
				}
			} else if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) || fault.Barriers.Load() != 1 {
				t.Errorf("unproven selection: %v, proof count=%d", err, fault.Barriers.Load())
			}
			if retryErr := runConnectorGuard(t, f, args); !errors.Is(retryErr, want) || errors.Is(retryErr, prooferr.ErrUncertainDurability) {
				t.Errorf("proven selection: %v", retryErr)
			}
			if !reflect.DeepEqual(before, taskfiles.Snapshot(t, f.Task.Dir)) {
				t.Fatal("guard changed task evidence")
			}
		})
	}
}

func connectorGuardRefusal(t *testing.T, scenario string) (*connectorFixture, Arguments, error) {
	t.Helper()
	var f *connectorFixture
	if scenario == "missing workspace" {
		state, _ := connectorfixture.Workspace(t)
		f = bindConnectorFixture(state)
	} else {
		f = bindConnectorFixture(connectorfixture.Open(t))
	}
	args := Arguments{Values: commandinput.Values{Command: scenario, Root: f.Store.Root, TaskID: f.Request.TaskID, Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProject: f.ProjectToken, ExpectedSpecSHA256: strings.Repeat("0", 64), ResumeAdmission: scenario == "resolve"}}, connectorOrigin: &f.Origin}
	switch scenario {
	case "fence":
		args.Command, args.Connector.FenceIfAbsent = "resolve", true
	case "missing workspace", "bad metadata":
		args.Command, args.Connector.ResumeAdmission = "resolve", true
		_, _, spec, _, err := f.Task.PreparedIdentity()
		if err != nil {
			t.Fatal(err)
		}
		args.Connector.ExpectedSpecSHA256 = spec
		if scenario == "bad metadata" {
			if err := os.WriteFile(filepath.Join(f.Task.Dir, "meta.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
				t.Fatal(err)
			}
			return f, args, controlrecord.ErrDuplicateKey
		}
	}
	return f, args, task.ErrRequestConflict
}

func runConnectorGuard(t *testing.T, f *connectorFixture, args Arguments) error {
	t.Helper()
	if args.Connector.ResumeAdmission {
		response := controlresponse.New("resolve")
		response.Connector = &connectorview.Response{}
		return connectorResumeGuardedContext(t.Context(), args, f.deps, f.Store, response).err
	}
	if args.Connector.FenceIfAbsent {
		_, err := connectorfence.Attributed(t.Context(), args.Values, args.connectorOrigin, f.Store)
		return err
	}
	guard, err := connectorrequest.Borrow(t.Context(), args.Values, args.connectorOrigin, f.Store, f.Task)
	if guard != nil {
		t.Fatal("rejected guard returned authority")
	}
	return err
}

func TestMatchedInteractionGuardProvesTaskBeforeInboxAccess(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	args := Arguments{Values: commandinput.Values{Command: "reply", Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProject: f.ProjectToken, ExpectedSpecSHA256: spec}}, connectorOrigin: &f.Origin}
	fault := &pathproof.Fault{Scope: f.Task.Dir}
	f.Store.SetFaultInjector(fault)
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	guard, err := connectorrequest.Borrow(t.Context(), args.Values, args.connectorOrigin, f.Store, f.Task)
	if guard != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Barriers.Load() != 1 {
		t.Errorf("interaction guard=%t err=%v barriers=%d", guard != nil, err, fault.Barriers.Load())
	}
	f.Store.SetFaultInjector(nil)
	guard, err = connectorrequest.Borrow(t.Context(), args.Values, args.connectorOrigin, f.Store, f.Task)
	if err != nil || guard == nil {
		t.Fatalf("retry guard=%t err=%v", guard != nil, err)
	}
	if err = guard.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func pathConnectorArguments(f *connectorFixture) Arguments {
	return Arguments{Values: commandinput.Values{Root: f.Store.Root, Cwd: f.Request.CanonicalCwd, Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProject: f.ProjectToken, ExpectedWorkspace: f.Request.ConnectorContext.WorkspaceConstraint.Token, RelativeProject: "."}}, connectorOrigin: f.Origin.Clone()}
}

func replaceConnectorProject(t *testing.T, f *connectorFixture) {
	t.Helper()
	if err := os.Rename(f.Request.CanonicalCwd, f.Request.CanonicalCwd+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.Request.CanonicalCwd, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestConnectorPathGuardPrepareAfterReplacement(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Path(t, nil))
	connectorfixture.Commit(t, f.Task, "accepted answer")
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(f.Task.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	replaceConnectorProject(t, f)
	a := pathConnectorArguments(f)
	for range 2 {
		if err = prepareGuardedDispatchContext(t.Context(), &a, f.deps); err != nil {
			t.Fatalf("same canonical path failed guarded preparation: %v", err)
		}
		if a.Cwd != f.Request.CanonicalCwd || !reflect.DeepEqual(a.connectorBinding, f.Request.ConnectorContext) {
			t.Fatalf("preparation changed the saved logical binding: %+v", a.connectorBinding)
		}
	}
	response, code := f.public(t, "resolve", f.Request.TaskID, "--expected-spec-sha256", spec, "--expected-workspace", f.ProjectToken, "--relative-project", ".", "--include-workspace-constraint")
	if code != 0 {
		t.Fatalf("path-bound preparation failed: code=%d %+v", code, response)
	}
	requirePathConnectorReceipt(t, f, response, spec)
	after, err := os.ReadFile(filepath.Join(f.Task.Dir, "task.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("preparation changed the saved request: %v", err)
	}
	if _, err = f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminal replay submitted new work: %v", err)
	}
}

func requirePathConnectorReceipt(t *testing.T, f *connectorFixture, response controlresponse.Envelope, spec string) {
	t.Helper()
	if response.Connector == nil || response.Connector.Receipt == nil {
		t.Fatalf("path-bound preparation lost receipt: %+v", response)
	}
	receipt := response.Connector.Receipt
	if receipt.SpecSHA256 != spec || receipt.ProjectToken != f.ProjectToken || receipt.Origin != f.Origin {
		t.Fatalf("path-bound preparation changed immutable receipt: %+v", receipt)
	}
}

func TestConnectorPathResumeReachesSavedProfileAfterReplacement(t *testing.T) {
	profileRefusal := errors.New("bounded profile refusal after successful path guard")
	profileCalls := 0
	deps := connectorDependencies()
	state := connectorfixture.Path(t, func(meta *metarecord.MetaRecord) {
		supervisor, options, _, _ := newOrdinarySubmissionReceiptSupervisor(t)
		t.Cleanup(func() {
			if err := supervisor.Close(); err != nil {
				t.Error(err)
			}
		})
		meta.SupervisorConfig = supervisor.Binding()
		meta.RunnerExecutable, meta.RunnerOwnership = applaunch.Executable(t), metarecord.RunnerOwnershipCustom
		meta.Environment, meta.EnvironmentRecorded = options.Environment, true
		deps.InitialSupervisorExecutable, deps.SupervisorOptions, deps.Environment = supervisor.Binding().ClientExecutable, options, options.Environment
		deps.PrepareProfile = func(request taskspec.TaskRecord) (PreparedProfile, error) {
			profileCalls++
			if request.Origin == nil || request.ConnectorContext == nil || !request.ConnectorContext.Project.IsPath() {
				t.Error("resume did not prepare the exact saved path request")
			}
			return PreparedProfile{}, profileRefusal
		}
	})
	f := &connectorFixture{State: *state, deps: deps}

	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	replaceConnectorProject(t, f)
	response, code := f.public(t, "resolve", f.Request.TaskID, "--resume-admission", "--expected-spec-sha256", spec, "--expected-workspace", f.ProjectToken, "--relative-project", ".")
	if code != 2 || profileCalls != 1 || !strings.Contains(response.Error, profileRefusal.Error()) {
		t.Fatalf("path resume failed before saved-profile preparation: code=%d calls=%d %+v", code, profileCalls, response)
	}
	if _, err = f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused profile submitted work: %v", err)
	}
}

func TestConnectorPathGuardRejectsDifferentRequestedDirectory(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Path(t, nil))
	a := pathConnectorArguments(f)
	a.Cwd = t.TempDir()
	if err := prepareGuardedDispatchContext(t.Context(), &a, f.deps); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different requested canonical path accepted: %v", err)
	}
}

func TestConnectorPathResumeKeepsExactOriginAndSpec(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Path(t, nil))
	connectorfixture.Commit(t, f.Task, "answer")
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	replaceConnectorProject(t, f)
	for _, field := range []string{"origin", "spec", "workspace"} {
		t.Run(field, func(t *testing.T) {
			requested := *f
			expectedSpec, workspace := spec, f.ProjectToken
			switch field {
			case "origin":
				requested.Origin.OperationID = "other-operation"
			case "spec":
				expectedSpec = strings.Repeat("f", 64)
			case "workspace":
				workspace = ""
			}
			args := []string{"resolve", f.Request.TaskID, "--resume-admission", "--expected-spec-sha256", expectedSpec}
			if workspace != "" {
				args = append(args, "--expected-workspace", workspace, "--relative-project", ".")
			}
			response, code := requested.public(t, args...)
			if code == 0 || response.Connector == nil || response.Connector.Receipt != nil {
				t.Fatalf("resume accepted changed %s: code=%d %+v", field, code, response)
			}
		})
	}
}

func TestConnectorPathLocalSuccessorIsExcludedFromGatewayControl(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Path(t, nil))
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	local := *f.Request
	local.TaskID, meta.TaskID, local.Origin = strings.Repeat("f", 32), strings.Repeat("f", 32), nil
	td, err := f.Store.CreateTask(local.TaskID, &local, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	response, code := f.public(t, "resolve", local.TaskID, "--include-workspace-constraint")
	if code == 0 || response.Connector == nil || response.Connector.Receipt != nil {
		t.Fatalf("local successor became a Gateway task: code=%d %+v", code, response)
	}
	inventory, err := f.Store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, f.RootToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range inventory.Entries {
		if entry.TaskID == local.TaskID {
			t.Fatal("Gateway inventory included a local path-bound successor")
		}
	}
}
