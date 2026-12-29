package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayschema"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preparedbytes"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedoutput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

func guardedContinuationCLIArguments(t *testing.T, f *connectorFixture, prior, fresh taskorigin.GatewayOrigin) []string {
	t.Helper()
	priorFile, freshFile := filepath.Join(t.TempDir(), "prior.json"), filepath.Join(t.TempDir(), "fresh.json")
	for path, origin := range map[string]taskorigin.GatewayOrigin{priorFile: prior, freshFile: fresh} {
		data, err := controlrecord.MarshalCanonical(origin)
		if err != nil {
			t.Fatal(err)
		}
		testfile.Write(t, path, data)
	}
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(f.ProjectToken))
	return []string{
		"continue", "--budget", "1m", "--task", f.Request.TaskID, "--id", strings.Repeat("f", 32), "--root", f.Store.Root,
		"--expected-root", f.RootToken, "--expected-project-sha256", hex.EncodeToString(hash[:]),
		"--expected-spec-sha256", spec, "--expected-origin", priorFile, "--origin", freshFile, "--json",
	}
}

func TestGuardedContinuationPublicParserKeepsDistinctIdentityInputs(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	fresh := f.Origin
	fresh.OperationID = "successor"
	args := guardedContinuationCLIArguments(t, f, f.Origin, fresh)
	parsed, err := ParseArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.TaskID != f.Request.TaskID || parsed.SuccessorTaskID != strings.Repeat("f", 32) || parsed.Connector.OriginFile == parsed.Connector.SuccessorOriginFile || parsed.Connector.ExpectedProjectSHA256 == "" {
		t.Fatalf("guarded identities changed during parse: %+v", parsed)
	}
	for _, flag := range []string{"--id", "--origin", "--expected-spec-sha256"} {
		without := omitContinuationFlag(args, flag)
		if _, err = ParseArguments(without); err == nil {
			t.Fatalf("guarded continue accepted missing %s", flag)
		}
	}
	bothStdin := slicesForContinuationFlags(args, map[string]string{"--origin": "-", "--expected-origin": "-"})
	if _, err = ParseArguments(bothStdin); err == nil {
		t.Fatal("two origin owners borrowed the same stdin")
	}
	ordinary, err := ParseArguments([]string{"continue", "--task", f.Request.TaskID, "--budget", "1m"})
	if err != nil || ordinary.Connector.HasGuards() || ordinary.SuccessorTaskID != "" {
		t.Fatalf("normal continue acquired new requirements: %+v %v", ordinary, err)
	}
}

func omitContinuationFlag(args []string, flag string) []string {
	result := make([]string, 0, len(args)-2)
	for index := 0; index < len(args); index++ {
		if args[index] == flag {
			index++
			continue
		}
		result = append(result, args[index])
	}
	return result
}

func slicesForContinuationFlags(args []string, replacements map[string]string) []string {
	result := append([]string(nil), args...)
	for index := 0; index+1 < len(result); index++ {
		if value, ok := replacements[result[index]]; ok {
			result[index+1] = value
		}
	}
	return result
}

func TestGuardedContinuationPublicOriginsRejectBeforeTaskMutation(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	fresh := f.Origin
	fresh.OperationID = "successor"
	wrongPrior := f.Origin
	wrongPrior.OperationID = "other-predecessor"
	cases := []struct {
		name         string
		prior, fresh taskorigin.GatewayOrigin
	}{
		{"wrong predecessor origin", wrongPrior, fresh},
		{"reused predecessor origin", f.Origin, f.Origin},
	}
	before := taskfiles.Snapshot(t, f.Store.Root)
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			args := guardedContinuationCLIArguments(t, f, test.prior, test.fresh)
			var stdout, stderr bytes.Buffer
			code := Run(args, &stdout, &stderr, f.deps)
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("exit=%d stdout=%q stderr=%q: %v", code, &stdout, &stderr, err)
			}
			if code == 0 || response.TaskRecord == "created" {
				t.Fatalf("origin mismatch admitted successor: code=%d %+v", code, response)
			}
			if !reflect.DeepEqual(before, taskfiles.Snapshot(t, f.Store.Root)) {
				t.Fatal("origin mismatch mutated durable task state")
			}
		})
	}
}

func TestSuccessorReceiptMatchesCanonicalSavedProjectHash(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	identity, err := f.Store.RecordedTaskIdentityContext(t.Context(), f.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := identity.ConnectorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(f.ProjectToken))
	a := Arguments{Values: commandinput.Values{TaskID: f.Request.TaskID, Root: f.Store.Root, Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProjectSHA256: hex.EncodeToString(hash[:])}}, connectorOrigin: f.Origin.Clone()}
	result := commandResult{response: controlresponse.New("continue")}
	result.response.TaskRecord = "created"
	result.response, result.code, result.err = connectorreceipt.Attach(t.Context(), a.Values, a.connectorOrigin, func() predicate.Registry { return f.deps.storeDependencies().registry() }, result.response, result.code, result.err)
	if result.code != 0 || result.err != nil || result.response.Connector == nil || !reflect.DeepEqual(result.response.Connector.Receipt, receipt) {
		t.Fatalf("canonical successor receipt did not match project hash: %+v", result)
	}
	// The hash comes from the exact token in durable evidence; there is no
	// current project lookup while matching the successor receipt.
	if err = os.Remove(f.Request.CanonicalCwd); err != nil {
		t.Fatal(err)
	}
	if err = connectorrequest.Match(a.Values, a.connectorOrigin, *receipt); err != nil {
		t.Fatal(err)
	}
}

// This composes public guarded continuation and result reads with production
// stores. Both turns use the existing canonical sealing fixture; no provider
// process, authenticated guardian, or native execution closure is represented.
func TestGuardedContinuationPublicRoundTripAndStableIDReplay(t *testing.T) {
	testCase, found := recordedcase.Named("codex/read-only")
	if !found {
		t.Fatal("Codex read-only fixture is unavailable")
	}
	fixture := newRecordedEnvironmentFixture(t, testCase)
	predecessor := newGuardedRoundTripPredecessor(t, fixture)
	fresh := predecessor.Origin
	fresh.OperationID = "successor"
	fresh.GatewayRequestSHA256 = strings.Repeat("b", 64)
	arguments := guardedContinuationCLIArguments(t, predecessor, predecessor.Origin, fresh)
	response := runGuardedRoundTripCLI(t, fixture.deps, arguments)
	const successorID = "ffffffffffffffffffffffffffffffff"
	receipt := requireGuardedRoundTripAdmission(t, response, successorID, fresh)
	assertGuardedRoundTripInheritance(t, fixture, predecessor.Request, successorID, fresh)

	// The finite supervisor exposes the admitted row without running a worker.
	// Replay must reuse it before the sealing fixture supplies terminal evidence.
	runnerqueue.Running(t, fixture.statusPath, predecessor.Request.RootID, successorID, 7)
	replay := runGuardedRoundTripCLI(t, fixture.deps, arguments)
	if replay.TaskID != successorID || replay.TaskRecord != "created" || replay.Connector == nil || !reflect.DeepEqual(replay.Connector.Receipt, receipt) {
		t.Fatalf("stable-ID replay changed the successor: %+v", replay)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "enqueue", 1)

	successor, err := predecessor.Store.OpenTask(successorID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, meta, err := successor.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	output := recordedoutput.Turn{Case: fixture.testCase, Session: fixture.session, Workspace: fixture.workspace}
	output.Seal(t, successor, meta.Predicate)
	assertGuardedRoundTripResult(t, fixture.deps, predecessor, successor, fresh)
	fixture.assertPredecessorUnchanged(t)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
}

// The pinned Gateway sends an origin with a binding or, for a project alias,
// without one. It must be able to read either reply after the task exists.
func TestGatewayReadsAdmissionRepliesWithAndWithoutABinding(t *testing.T) {
	reply := gatewayschema.Load(t, "internal/connector", "cliResponse")
	for _, binding := range []string{"", "opaque"} {
		for _, mode := range []string{"ordinary", "interactive"} {
			t.Run("binding="+binding+"/"+mode, func(t *testing.T) {
				for name, response := range gatewayAdmissionReplies(t, binding, mode == "interactive") {
					if rejected := gatewayschema.Rejected(t, response, reply); len(rejected) != 0 {
						t.Errorf("%s created a task, but the pinned Gateway rejects the reply for %v", name, rejected)
					}
				}
			})
		}
	}
}

func gatewayAdmissionReplies(t *testing.T, binding string, interactive bool) map[string][]byte {
	t.Helper()
	testCase, found := recordedcase.Named("codex/read-only")
	if !found {
		t.Fatal("Codex read-only fixture is unavailable")
	}
	fixture := newRecordedEnvironmentFixture(t, testCase)
	predecessor := newGuardedRoundTripPredecessor(t, fixture)
	fresh := predecessor.Origin
	fresh.OperationID, fresh.GatewayRequestSHA256, fresh.Binding = "fresh", strings.Repeat("b", 64), binding
	successor := fresh
	successor.OperationID = "successor"
	replies := map[string][]byte{}
	for name, arguments := range map[string][]string{
		"dispatch": guardedDispatchCLIArguments(t, fixture, predecessor, fresh),
		"continue": guardedContinuationCLIArguments(t, predecessor, predecessor.Origin, successor),
	} {
		var stdout, stderr bytes.Buffer
		code := Run(append(arguments, fmt.Sprintf("--interactive=%t", interactive)), &stdout, &stderr, fixture.deps)
		if code != 0 || !strings.Contains(stdout.String(), `"task_record":"created"`) {
			t.Fatalf("%s: exit %d, stdout %s, stderr %s", name, code, stdout.String(), stderr.String())
		}
		replies[name] = stdout.Bytes()
	}
	return replies
}

func guardedDispatchCLIArguments(t *testing.T, fixture *recordedEnvironmentFixture, f *connectorFixture, origin taskorigin.GatewayOrigin) []string {
	t.Helper()
	brief, originFile := filepath.Join(t.TempDir(), "brief"), filepath.Join(t.TempDir(), "origin.json")
	data, err := controlrecord.MarshalCanonical(origin)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, brief, []byte("fresh brief\n"))
	testfile.Write(t, originFile, data)
	return []string{
		"dispatch", "--budget", "1m", "--id", strings.Repeat("1", 32), "--provider", fixture.testCase.Provider, "--permission", fixture.testCase.Mode,
		"--model", "fixture-model", "--effort", "high", "--cwd", fixture.workspace, "--brief", brief, "--root", fixture.root,
		"--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--origin", originFile,
		"--pueue-config", fixture.supervisor.Binding().ConfigPath, "--json",
	}
}

func requireGuardedRoundTripAdmission(t *testing.T, response controlresponse.Envelope, id string, origin taskorigin.GatewayOrigin) *connectorselect.Receipt {
	t.Helper()
	if response.TaskRecord != "created" || response.TaskID != id || response.Admission != task.AdmissionAdmitted.String() || response.Connector == nil || response.Connector.Receipt == nil {
		t.Fatalf("guarded continuation omitted the stable successor receipt: %+v", response)
	}
	receipt := response.Connector.Receipt
	if receipt.TaskID != id || receipt.Origin != origin {
		t.Fatalf("successor receipt retained predecessor correlation: %+v", receipt)
	}
	return receipt
}

// The store owns immutable task/context records. This setup is their only
// writer; public continuation and result commands read the same durable owner.
func newGuardedRoundTripPredecessor(t *testing.T, fixture *recordedEnvironmentFixture) *connectorFixture {
	t.Helper()
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = store.EnableWorkspaceConnectorContext(t.Context(), true, true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	origin := taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "predecessor", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	if _, err = store.OriginBarrierContext(t.Context(), origin.GatewayID, "initial", "", origin.AdmissionGeneration, root); err != nil {
		t.Fatal(err)
	}
	inventory, err := store.OriginInventoryContext(t.Context(), origin.GatewayID, origin.AdmissionGeneration, "", 10, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.OriginReopenContext(t.Context(), origin.GatewayID, "initial", origin.AdmissionGeneration, inventory.CompletenessReceipt, root); err != nil {
		t.Fatal(err)
	}
	project, err := projectdir.ObservePath(t.Context(), fixture.workspace)
	if err != nil {
		t.Fatal(err)
	}
	projectToken, err := projecttoken.Encode(project)
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("inherit this exact predecessor brief\n")
	request, err := admissionrequest.BuildRequest(store.RootID, strings.Repeat("b", 32), fixture.testCase.Provider, fixture.workspace, taskrequest.TaskConfig{
		Permission: fixture.testCase.Mode, Budget: "1m0s", Model: "fixture-model", Effort: "high", OutputSilenceTimeout: "30s",
	}, brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Origin = origin.Clone()
	request.ConnectorContext = &taskconnector.ConnectorContext{
		RootToken: root, Project: project,
		WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: projectToken, RelativeProject: "."},
	}
	candidate, err := fixture.deps.Catalog.Candidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, true)
	if err != nil {
		t.Fatal(err)
	}
	meta := tasktaskmeta.NewMeta(request, profile, fixture.supervisor.Binding(), fixture.runner, metarecord.RunnerOwnershipManaged, "guarded-round-trip-test")
	td, err := store.CreateTaskContext(t.Context(), request.TaskID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	output := recordedoutput.Turn{Case: fixture.testCase, Session: fixture.session, Workspace: fixture.workspace}
	output.Seal(t, td, meta.Predicate)
	fixture.predecessorID, fixture.predecessor = request.TaskID, preparedbytes.Read(t, td.Dir)
	return &connectorFixture{State: connectorfixture.State{Store: store, Task: td, Request: &request, Origin: origin, RootToken: root, ProjectToken: projectToken}, deps: fixture.deps}
}

func assertGuardedRoundTripInheritance(t *testing.T, fixture *recordedEnvironmentFixture, predecessor *taskspec.TaskRecord, id string, fresh taskorigin.GatewayOrigin) {
	t.Helper()
	request, _ := fixture.loadRecords(t, id)
	if request.ConnectorContext == nil || request.ConnectorContext.Project.Kind != taskdirectory.PathDirectoryBinding {
		t.Fatalf("successor lost the path-bound execution context: %+v", request.ConnectorContext)
	}
	if request.Provider != predecessor.Provider || request.CanonicalCwd != predecessor.CanonicalCwd || request.Mode != predecessor.Mode || !reflect.DeepEqual(request.RequestedConfig, predecessor.RequestedConfig) {
		t.Fatalf("successor changed inherited execution configuration: %+v", request)
	}
	if !reflect.DeepEqual(request.ConnectorContext, predecessor.ConnectorContext) || !reflect.DeepEqual(request.Workspace, predecessor.Workspace) {
		t.Fatalf("successor changed inherited workspace/context: %+v", request)
	}
	if !reflect.DeepEqual(request.Origin, &fresh) || reflect.DeepEqual(request.Origin, predecessor.Origin) {
		t.Fatalf("successor did not use fresh correlation: %+v", request.Origin)
	}
	assertGuardedRoundTripInput(t, fixture, predecessor, request)
}

func assertGuardedRoundTripInput(t *testing.T, fixture *recordedEnvironmentFixture, predecessor, successor *taskspec.TaskRecord) {
	t.Helper()
	if prior := successor.PriorSession; prior == nil || prior.Provider != predecessor.Provider || prior.ConversationID != fixture.session || prior.PredecessorTaskID != predecessor.TaskID {
		t.Fatalf("successor lost the exact predecessor session: %+v", prior)
	}
	records := preparedbytes.Read(t, fixture.taskDir(successor.TaskID))
	if !bytes.Equal(records["brief.md"], fixture.predecessor["brief.md"]) || successor.BriefSHA256 != predecessor.BriefSHA256 || successor.BriefLength != predecessor.BriefLength {
		t.Fatal("omitted follow-up brief did not inherit the exact saved bytes")
	}
}

func assertGuardedRoundTripResult(t *testing.T, deps Dependencies, predecessor *connectorFixture, successor *taskdir.TaskDir, origin taskorigin.GatewayOrigin) {
	t.Helper()
	_, _, spec, _, err := successor.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	originPath := filepath.Join(t.TempDir(), "successor-origin.json")
	encoded, err := controlrecord.MarshalCanonical(origin)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, originPath, encoded)
	hash := sha256.Sum256([]byte(predecessor.ProjectToken))
	guards := []string{
		"--root", predecessor.Store.Root, "--expected-root", predecessor.RootToken,
		"--expected-project-sha256", hex.EncodeToString(hash[:]), "--expected-spec-sha256", spec, "--expected-origin", originPath, "--json",
	}
	collected := runGuardedRoundTripCLI(t, deps, append([]string{"collect", successor.TaskID}, guards...))
	if collected.Publication != "committed" || collected.Outcome == nil || collected.Outcome.Verdict != task.VerdictCommitted || collected.Payload == nil {
		t.Fatalf("fixture-sealed successor was not accepted by public collect: %+v", collected)
	}
	descriptorPath := filepath.Join(t.TempDir(), "payload.json")
	encoded, err = controlrecord.MarshalCanonical(*collected.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptorPath, encoded)
	arguments := append([]string{"result", "read", successor.TaskID, "--expected-descriptor", descriptorPath, "--limit", "64"}, guards...)
	result := runGuardedRoundTripCLI(t, deps, arguments)
	if result.Publication != "committed" || result.Connector == nil || result.Connector.ResultRange == nil || string(result.Connector.ResultRange.Data) != "answer" {
		t.Fatalf("guarded result did not return the fixture answer: %+v", result)
	}
}

func runGuardedRoundTripCLI(t *testing.T, deps Dependencies, arguments []string) controlresponse.Envelope {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(arguments, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("public %s exit=%d stdout=%q stderr=%q: %v", arguments[0], code, &stdout, &stderr, err)
	}
	if code != 0 || response.Failure != nil {
		t.Fatalf("public %s exit=%d response=%s stderr=%q", arguments[0], code, &stdout, &stderr)
	}
	return response
}

func TestContinueCallerBriefInputIsCorrectableWithoutSuccessor(t *testing.T) {
	for _, name := range []string{"missing", "oversized"} {
		t.Run(name, func(t *testing.T) {
			fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
			path := filepath.Join(fixture.workspace, "private-override.md")
			if name == "oversized" {
				if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, task.MaxBriefSize+1), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			code, response := runBriefContinuation(t, fixture, fixture.predecessorID, path)
			if code != 2 || response.Command != "continue" || response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "invalid_request" || response.Failure.Stage != "validate-request" || response.Failure.NextAction != "correct_request" {
				t.Fatalf("caller brief failure is not correctable: exit=%d response=%+v", code, response)
			}
			if strings.Contains(response.Error, path) {
				t.Fatal("public error exposed a private brief path")
			}
			fixture.assertPredecessorUnchanged(t)
			assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
			assertOnlyPredecessorTask(t, fixture)
		})
	}
}

func TestContinuePredecessorFailureIsNotCorrectableBriefInput(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	code, response := runBriefContinuation(t, fixture, strings.Repeat("9", 32), filepath.Join(fixture.workspace, "missing-override.md"))
	if code != 1 || response.Command != "continue" || response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "continuation_unavailable" || response.Failure.Stage != "load-predecessor" || response.Failure.NextAction != "stop_and_report" {
		t.Fatalf("missing predecessor was relabeled as caller input: exit=%d response=%+v", code, response)
	}
	fixture.assertPredecessorUnchanged(t)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
	assertOnlyPredecessorTask(t, fixture)
}

func TestContinueValidBriefOverrideAdmitsExactBytes(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	want := []byte("replacement\r\ntrailing space \n\n")
	path := filepath.Join(fixture.workspace, "override.md")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	code, response := runBriefContinuation(t, fixture, fixture.predecessorID, path)
	if code != 0 || response.TaskRecord != "created" || response.TaskID == "" || response.Failure != nil {
		t.Fatalf("valid brief override was not admitted: exit=%d response=%+v", code, response)
	}
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, err := store.OpenTask(response.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	got, err := td.ReadBrief()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("admitted override changed exact bytes: %v", err)
	}
	fixture.assertPredecessorUnchanged(t)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
}

func runBriefContinuation(t *testing.T, fixture *recordedEnvironmentFixture, predecessor, path string) (int, controlresponse.Envelope) {
	t.Helper()
	args := fixture.command().Arguments(t, continueEntryPoint, fixture.supervisor.Binding().ConfigPath)
	for index := range args {
		if args[index] == fixture.predecessorID {
			args[index] = predecessor
		}
	}
	args = append(args, "--brief", path)
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, fixture.deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("continue exit=%d stdout=%q stderr=%q: %v", code, &stdout, &stderr, err)
	}
	return code, response
}

func assertOnlyPredecessorTask(t *testing.T, fixture *recordedEnvironmentFixture) {
	t.Helper()
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ids, err := store.TaskIDs(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != fixture.predecessorID {
		t.Fatalf("failed continuation created task state: ids=%v err=%v", ids, err)
	}
}
