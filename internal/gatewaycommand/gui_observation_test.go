package gatewaycommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type guiInvocationObserver struct {
	request gatewayservice.GUIUpgradeInvocationComparison
	calls   int
	err     error
}

func (o *guiInvocationObserver) ObserveGUIUpgradeInvocation(_ context.Context, request gatewayservice.GUIUpgradeInvocationComparison) (gatewayservice.GUIUpgradeInvocationObservation, error) {
	o.calls++
	o.request = request
	return gatewayservice.GUIUpgradeInvocationObservation{State: "observed", ObservedAt: time.Now().UTC(), Retained: &gatewayservice.GUIUpgradeRetainedFacts{SelectedExecutable: "/retained/installation", ScopeMatches: true, SavedSourceMatches: true}}, o.err
}

func TestGatewayUpgradeInvocationObservationIsExplicitAndPassive(t *testing.T) {
	f := newUpgradeFixture(t)
	observer := &guiInvocationObserver{}
	f.dependencies.GUIUpgradeObserver = observer
	before := upgradeTreeSnapshot(t, f.profile)
	response, code := f.run(t, true)
	if code != 0 || response.Upgrade.InvocationObservation != nil || observer.calls != 0 {
		t.Fatal("ordinary preview observed GUI state")
	}
	for _, jsonOutput := range []bool{true, false} {
		var output, diagnostic bytes.Buffer
		code := Run(boundedTestContext(t), Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveInvocation: true}, f.root, jsonOutput, &output, &diagnostic, f.dependencies)
		if code != 0 || diagnostic.Len() != 0 {
			t.Fatalf("passive command failed: exit=%d diagnostic=%s", code, diagnostic.String())
		}
		assertGUIInvocationPublicOutput(t, output.Bytes(), f.rootToken, jsonOutput)
	}
	if observer.calls != 2 || observer.request.Executable != f.newExecutable || observer.request.SavedSource.Executable != f.oldExecutable {
		t.Fatalf("passive input gained authority or changed source: %+v", observer.request)
	}
	assertGUIUpgradeNoEffects(t, f)
	if !reflect.DeepEqual(before, upgradeTreeSnapshot(t, f.profile)) {
		t.Fatal("passive command changed profile")
	}
}

func TestGatewayUpgradeConflictProjectionPreservesWholeError(t *testing.T) {
	conflict := gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictRetainedTarget, gatewayservice.GUIConflictSelectedExecutableChanged)
	other := gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictRetainedSource, gatewayservice.GUIConflictSavedSourceChanged)
	for _, test := range []struct {
		name   string
		err    error
		detail bool
	}{
		{"pure", conflict, true},
		{"matching join", errors.Join(conflict, conflict), true},
		{"different comparisons", errors.Join(conflict, other), false},
		{"record fault", errors.Join(conflict, gatewayservice.ErrGUIUpgradeRecord), false},
		{"context fault", errors.Join(conflict, context.Canceled), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output, diagnostic bytes.Buffer
			response := Response{Action: "upgrade", SourceConflict: &gatewayservice.GUIUpgradeSourceConflictDetail{Stage: gatewayservice.GUIConflictChildSource, Cause: gatewayservice.GUIConflictSavedSourceChanged}}
			if code := present(response, test.err, true, &output, &diagnostic); code != 1 {
				t.Fatalf("wrong conflict exit: %d", code)
			}
			var decoded Response
			if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			wantFailure := "gateway_source_conflict"
			if test.name == "record fault" {
				wantFailure = "gateway_upgrade_record_invalid"
			}
			if decoded.Failure != wantFailure || (decoded.SourceConflict != nil) != test.detail {
				t.Fatalf("wrong whole-error projection: %s", output.String())
			}
			if test.detail && (decoded.SourceConflict.Stage != gatewayservice.GUIConflictRetainedTarget || decoded.SourceConflict.Cause != gatewayservice.GUIConflictSelectedExecutableChanged) {
				t.Fatalf("wrong detail: %+v", decoded.SourceConflict)
			}
		})
	}
}

func TestGatewayUpgradeDecodeRejectsUnvalidatedConflictDetail(t *testing.T) {
	call := invocation{profile: "/selected/profile"}
	result := gatewayservice.GUIUpgradeResult{ExitCode: 0, Response: json.RawMessage(`{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","source_conflict":{"stage":"/private/example","cause":"arbitrary"}}`)}
	_, reply, err := call.decodeGUIUpgradeResult(result, Response{}, nil)
	if !errors.Is(err, gatewayservice.ErrGUIUpgradeRecord) || reply.SourceConflict != nil {
		t.Fatalf("consumer accepted unvalidated source_conflict: detail=%+v err=%v", reply.SourceConflict, err)
	}
}

func TestGatewayUpgradeDecodeValidatesConflictAssociation(t *testing.T) {
	for _, kind := range []string{"valid", "legacy", "unknown_stage", "unknown_cause", "wrong_pair", "success", "wrong_next_action", "wrong_exit"} {
		t.Run(kind, func(t *testing.T) {
			reply, code := guiConflictTransportFixture(kind)
			data, err := json.Marshal(reply)
			if err != nil {
				t.Fatal(err)
			}
			call := invocation{profile: reply.Profile}
			_, observed, err := call.decodeGUIUpgradeResult(gatewayservice.GUIUpgradeResult{ExitCode: code, Response: data}, Response{}, nil)
			if kind == "valid" || kind == "legacy" {
				if err != nil || observed.guiExitCode == nil || *observed.guiExitCode != 1 || !reflect.DeepEqual(observed.SourceConflict, reply.SourceConflict) {
					t.Fatalf("supported transport rejected: %+v %v", observed, err)
				}
			} else if !errors.Is(err, gatewayservice.ErrGUIUpgradeRecord) || observed.SourceConflict != nil {
				t.Fatalf("invalid transport accepted: %+v %v", observed, err)
			}
		})
	}
}

func assertGUIInvocationPublicOutput(t *testing.T, data []byte, rootToken string, jsonOutput bool) {
	t.Helper()
	if bytes.Contains(data, []byte(rootToken)) {
		t.Fatal("observation leaked root token")
	}
	if !jsonOutput {
		if !bytes.Contains(data, []byte("invocation_observation=observed")) || !bytes.Contains(data, []byte("retained_selected_executable=/retained/installation")) {
			t.Fatalf("missing human observation: %s", data)
		}
		return
	}
	var response Response
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}
	if response.Upgrade.InvocationObservation == nil || response.Upgrade.InvocationObservation.State != "observed" || response.Upgrade.InvocationObservation.Retained.SelectedExecutable != "/retained/installation" {
		t.Fatalf("missing public observation: %+v", response.Upgrade)
	}
}

func assertGUIUpgradeNoEffects(t *testing.T, f *upgradeFixture) {
	t.Helper()
	if len(f.services.calls) != 0 || f.native.inspections != 0 || f.native.ensures != 0 || f.native.verifications != 0 || f.gui.starts != 0 {
		t.Fatal("observation executed maintenance, service or GUI work")
	}
}

func guiConflictTransportFixture(kind string) (Response, int) {
	reply := Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: "/selected/profile", Failure: "gateway_source_conflict", NextAction: "inspect_same_profile", SourceConflict: &gatewayservice.GUIUpgradeSourceConflictDetail{Stage: gatewayservice.GUIConflictChildSource, Cause: gatewayservice.GUIConflictSavedSourceChanged}}
	code := 1
	switch kind {
	case "legacy":
		reply.SourceConflict = nil
	case "unknown_stage":
		reply.SourceConflict.Stage = "/private/example"
	case "unknown_cause":
		reply.SourceConflict.Cause = "arbitrary"
	case "wrong_pair":
		reply.SourceConflict.Cause = gatewayservice.GUIConflictRuntimePATHChanged
	case "success":
		reply.Failure = ""
		code = 0
	case "wrong_next_action":
		reply.NextAction = "other"
	case "wrong_exit":
		code = 3
	}
	return reply, code
}

type guiChildSourceClient struct {
	Client
	reads        int
	changeOnRead int
	readFault    error
}

func (c *guiChildSourceClient) ProfileMigrationSource(ctx context.Context, profile string) (deviceclient.LocalContextInfo, error) {
	c.reads++
	if c.readFault != nil {
		return deviceclient.LocalContextInfo{}, c.readFault
	}
	local, err := c.Client.ProfileMigrationSource(ctx, profile)
	if err == nil && c.changeOnRead != 0 && c.reads >= c.changeOnRead {
		local.DelegateExecutable += "-different-source"
	}
	return local, err
}

func TestGUIUpgradeChildConflictProducersSerializeValidatedDetails(t *testing.T) {
	for _, test := range []struct {
		name        string
		stage       gatewayservice.GUIUpgradeConflictStage
		cause       gatewayservice.GUIUpgradeConflictCause
		sourceReads int
		upgrade     bool
	}{
		{"scope", gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictScopeChanged, 0, false},
		{"acceptance", gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictAcceptanceChanged, 0, false},
		{"PATH", gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictRuntimePATHChanged, 0, false},
		{"child_source", gatewayservice.GUIConflictChildSource, gatewayservice.GUIConflictSavedSourceChanged, 1, false},
		{"current_source", gatewayservice.GUIConflictCurrentSource, gatewayservice.GUIConflictSavedSourceChanged, 2, true},
		{"source_read_fault", "", "", 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newUpgradeFixture(t)
			source := &guiChildSourceClient{Client: f.dependencies.Client}
			f.dependencies.Client = source
			f.dependencies.Environment = []string{"PATH=/captured/child/runtime"}
			request := guiChildProducerRequest(f, source, test.name)
			call := invocation{root: f.root, profile: f.profile, dependencies: f.dependencies, arguments: Arguments{Action: "upgrade", AcceptExecutionPolicyRemoval: true}}
			initial := Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: f.profile, Online: "unknown", ExecutionReadiness: "unknown"}
			before := upgradeTreeSnapshot(t, f.profile)
			reply, result, operationErr := call.executeGUIUpgrade(boundedTestContext(t), request, initial)
			if !errors.Is(operationErr, task.ErrRequestConflict) || source.reads != test.sourceReads {
				t.Fatalf("wrong child refusal path: reads=%d want=%d err=%v", source.reads, test.sourceReads, operationErr)
			}
			if source.readFault != nil && !errors.Is(operationErr, source.readFault) {
				t.Fatalf("SDK read fault was discarded: %v", operationErr)
			}
			var want *gatewayservice.GUIUpgradeSourceConflictDetail
			if test.stage != "" {
				want = &gatewayservice.GUIUpgradeSourceConflictDetail{Stage: test.stage, Cause: test.cause}
			}
			assertGUIChildProducerTransport(t, call, initial, reply, result, want, test.upgrade)
			assertGUIUpgradeNoEffects(t, f)
			if !reflect.DeepEqual(before, upgradeTreeSnapshot(t, f.profile)) {
				t.Fatal("child conflict changed profile records")
			}
		})
	}
}

func guiChildProducerRequest(f *upgradeFixture, source *guiChildSourceClient, kind string) gatewayservice.GUIUpgradeRequest {
	request := gatewayservice.GUIUpgradeRequest{Version: 1, Invocation: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Profile: f.profile, Root: f.root, ExpectedRoot: f.rootToken, SavedSource: gatewayservice.GUIUpgradeSource{Executable: f.oldExecutable, Root: f.root, Context: f.rootToken}, Executable: f.newExecutable, Accepted: true, RuntimePATH: "/captured/child/runtime", PATHSource: "prior_receipt", Deadline: time.Now().Add(time.Minute)}
	switch kind {
	case "scope":
		request.Profile += "-different"
	case "acceptance":
		request.Accepted = false
	case "PATH":
		request.RuntimePATH += "-different"
	case "child_source":
		source.changeOnRead = 1
	case "current_source":
		source.changeOnRead = 2
	case "source_read_fault":
		source.readFault = errors.New("fixture-only SDK source read failure")
	}
	return request
}

func assertGUIChildProducerTransport(t *testing.T, call invocation, initial, reply Response, result gatewayservice.GUIUpgradeResult, want *gatewayservice.GUIUpgradeSourceConflictDetail, upgrade bool) {
	t.Helper()
	if !reflect.DeepEqual(reply.SourceConflict, want) {
		t.Fatalf("real child producer omitted or changed source_conflict: got=%+v want=%+v", reply.SourceConflict, want)
	}
	if reply.Failure != "gateway_source_conflict" || reply.NextAction != "inspect_same_profile" || result.ExitCode != 1 {
		t.Fatalf("child conflict changed public association: failure=%s next=%s exit=%d", reply.Failure, reply.NextAction, result.ExitCode)
	}
	if (reply.Upgrade != nil) != upgrade {
		t.Fatalf("wrong child progress boundary: upgrade=%+v want_present=%t", reply.Upgrade, upgrade)
	}
	if err := gatewayservice.ValidateGUIUpgradeSourceConflict(reply.SourceConflict, reply.Failure, reply.NextAction, result.ExitCode); err != nil {
		t.Fatalf("real child produced an invalid detail association: %v", err)
	}
	var serialized Response
	if err := json.Unmarshal(result.Response, &serialized); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(serialized.SourceConflict, want) {
		t.Fatalf("before-marshal projection lost detail: got=%+v want=%+v", serialized.SourceConflict, want)
	}
	_, decoded, err := call.decodeGUIUpgradeResult(result, initial, nil)
	if err != nil || decoded.guiExitCode == nil || *decoded.guiExitCode != 1 || !reflect.DeepEqual(decoded.SourceConflict, want) {
		t.Fatalf("real child detail did not survive decoder: reply=%+v err=%v", decoded, err)
	}
	if (decoded.Upgrade != nil) != upgrade {
		t.Fatalf("decoder changed child progress boundary: upgrade=%+v want_present=%t", decoded.Upgrade, upgrade)
	}
}

type guiProgressObserver struct {
	progress *gatewayservice.GUIUpgradeProgressFacts
	err      error
	calls    int
}

func (o *guiProgressObserver) ObserveGUIUpgradeProgress(context.Context, gatewayservice.GUIUpgradeInvocationComparison) (gatewayservice.GUIUpgradeInvocationObservation, error) {
	o.calls++
	return gatewayservice.GUIUpgradeInvocationObservation{ObservedAt: time.Now().UTC(), State: "observed", Retained: &gatewayservice.GUIUpgradeRetainedFacts{SelectedExecutable: "/retained/installation", ScopeMatches: true, SavedSourceMatches: true}, Progress: o.progress}, o.err
}

func TestGatewayUpgradeProgressObservationValidatesReferencesBeforePresentation(t *testing.T) {
	for _, kind := range []string{"valid", "invalid_expected", "invalid_result", "observer_fault"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeFixture(t)
			progress := &gatewayservice.GUIUpgradeProgressFacts{RequestDeadline: time.Now().UTC(), ExpectedOperation: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ResultPresent: true, Result: &gatewayservice.GUIUpgradeResultSynopsis{ExitCode: 1, HasUpgradeProgress: true, PhaseSupported: true, Phase: "verify_current_installation", OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
			observer := &guiProgressObserver{progress: progress}
			switch kind {
			case "invalid_expected":
				progress.ExpectedOperation = "/private/invalid-op-canary"
			case "invalid_result":
				progress.Result.OperationID = "/private/invalid-op-canary"
			case "observer_fault":
				observer.err = gatewayservice.ErrGUIUpgradeRecord
			}
			immutable := &guiInvocationObserver{}
			f.dependencies.GUIUpgradeProgress, f.dependencies.GUIUpgradeObserver = observer, immutable
			before := upgradeTreeSnapshot(t, f.profile)
			var output, diagnostic bytes.Buffer
			code := Run(boundedTestContext(t), Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveProgress: true}, f.root, true, &output, &diagnostic, f.dependencies)
			assertGUIProgressCommandReply(t, output.Bytes(), code, kind)
			if kind == "valid" {
				output.Reset()
				if humanCode := Run(boundedTestContext(t), Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveProgress: true}, f.root, false, &output, &diagnostic, f.dependencies); humanCode != 0 || !bytes.Contains(output.Bytes(), []byte("recorded_phase=verify_current_installation")) {
					t.Fatalf("missing human progress: %s exit=%d", output.String(), humanCode)
				}
			}
			if observer.calls == 0 || immutable.calls != 0 {
				t.Fatal("progress mode used immutable-only observer")
			}
			assertGUIUpgradeNoEffects(t, f)
			if !reflect.DeepEqual(before, upgradeTreeSnapshot(t, f.profile)) {
				t.Fatal("progress command changed profile")
			}
		})
	}
}

func assertGUIProgressCommandReply(t *testing.T, data []byte, code int, kind string) {
	t.Helper()
	var response Response
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}
	observation := response.Upgrade.InvocationObservation
	if observation == nil {
		t.Fatal("progress observation missing")
	}
	if kind == "valid" {
		if code != 0 || observation.State != "observed" || observation.Progress == nil || observation.Progress.Result == nil || observation.Progress.Result.Phase != "verify_current_installation" {
			t.Fatalf("valid progress rejected: %s exit=%d", data, code)
		}
		return
	}
	if code != 1 || response.Failure != "gateway_upgrade_record_invalid" || observation.State != "unobserved" || observation.Retained != nil || observation.Progress != nil {
		t.Fatalf("fault fabricated progress: %s exit=%d", data, code)
	}
	if bytes.Contains(data, []byte("/private/invalid-op-canary")) {
		t.Fatal("invalid Native operation reference echoed")
	}
}

func TestGatewayUpgradeEffectDecoderRejectsPassiveObservationMetadata(t *testing.T) {
	for _, kind := range []string{"absent", "null", "injected", "injected_invalid_exit"} {
		t.Run(kind, func(t *testing.T) {
			initial := Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: "/selected/profile", Upgrade: &UpgradeObservation{Phase: "preview"}}
			payload, exitCode := guiEffectDecoderMetadataFixture(kind)
			call := invocation{profile: initial.Profile}
			_, reply, err := call.decodeGUIUpgradeResult(gatewayservice.GUIUpgradeResult{ExitCode: exitCode, Response: payload}, initial, nil)
			if kind == "injected" || kind == "injected_invalid_exit" {
				if !errors.Is(err, gatewayservice.ErrGUIUpgradeRecord) || !reflect.DeepEqual(reply, initial) {
					t.Fatalf("effecting decoder accepted passive observation metadata: reply=%+v err=%v", reply, err)
				}
				return
			}
			if err != nil || reply.guiExitCode == nil || *reply.guiExitCode != 0 || reply.Upgrade == nil || reply.Upgrade.Phase != "complete" || reply.Upgrade.InvocationObservation != nil {
				t.Fatalf("legacy effect metadata rejected: reply=%+v err=%v", reply, err)
			}
		})
	}
}

func guiEffectDecoderMetadataFixture(kind string) (json.RawMessage, int) {
	payload := `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false}}}`
	if kind != "absent" {
		payload = `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false},"invocation_observation":null}}`
	}
	if kind == "injected" || kind == "injected_invalid_exit" {
		payload = `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false},"invocation_observation":{"state":"observed","progress":{"expected_operation":"/private/canary-operation","result":{"phase":"/private/canary-phase","operation_id":"/private/canary-operation"}}}}}`
	}
	exitCode := 0
	if kind == "injected_invalid_exit" {
		exitCode = -1
	}
	return json.RawMessage(payload), exitCode
}
