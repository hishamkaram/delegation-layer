package gatewaycommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/historysnapshot"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guiresult"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type guiInvocationObserver struct {
	request guiobservation.GUIUpgradeInvocationComparison
	calls   int
	err     error
}

func (o *guiInvocationObserver) ObserveGUIUpgradeInvocation(_ context.Context, request guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error) {
	o.calls++
	o.request = request
	return guiobservation.GUIUpgradeInvocationObservation{State: "observed", ObservedAt: time.Now().UTC(), Retained: &guiobservation.GUIUpgradeRetainedFacts{SelectedExecutable: "/retained/installation", ScopeMatches: true, SavedSourceMatches: true}}, o.err
}

func TestGatewayUpgradeInvocationObservationIsExplicitAndPassive(t *testing.T) {
	f := newUpgradeFixture(t)
	observer := &guiInvocationObserver{}
	f.dependencies.GUIUpgradeObserver = observer
	before := historysnapshot.Tree(t, f.profile)
	response, code := f.run(t, true)
	if code != 0 || response.Upgrade.InvocationObservation != nil || observer.calls != 0 {
		t.Fatal("ordinary preview observed GUI state")
	}
	for _, jsonOutput := range []bool{true, false} {
		var output, diagnostic bytes.Buffer
		code := Run(testcontext.Bounded(t), input.Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveInvocation: true}, f.root, jsonOutput, &output, &diagnostic, f.dependencies)
		if code != 0 || diagnostic.Len() != 0 {
			t.Fatalf("passive command failed: exit=%d diagnostic=%s", code, diagnostic.String())
		}
		assertGUIInvocationPublicOutput(t, output.Bytes(), f.rootToken, jsonOutput)
	}
	if observer.calls != 2 || observer.request.Executable != f.newExecutable || observer.request.SavedSource.Executable != f.oldExecutable {
		t.Fatalf("passive input gained authority or changed source: %+v", observer.request)
	}
	assertGUIUpgradeNoEffects(t, f)
	if !reflect.DeepEqual(before, historysnapshot.Tree(t, f.profile)) {
		t.Fatal("passive command changed profile")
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
	var response gatewayreply.Response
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

type guiChildSourceClient struct {
	sdk.Client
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
		stage       sourceconflict.ConflictStage
		cause       sourceconflict.ConflictCause
		sourceReads int
		upgrade     bool
	}{
		{"scope", sourceconflict.ConflictChildIdentity, sourceconflict.ConflictScopeChanged, 0, false},
		{"acceptance", sourceconflict.ConflictChildIdentity, sourceconflict.ConflictAcceptanceChanged, 0, false},
		{"PATH", sourceconflict.ConflictChildIdentity, sourceconflict.ConflictRuntimePATHChanged, 0, false},
		{"child_source", sourceconflict.ConflictChildSource, sourceconflict.ConflictSavedSourceChanged, 1, false},
		{"current_source", sourceconflict.ConflictCurrentSource, sourceconflict.ConflictSavedSourceChanged, 2, true},
		{"source_read_fault", "", "", 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newUpgradeFixture(t)
			source := &guiChildSourceClient{Client: f.dependencies.Client}
			f.dependencies.Client = source
			f.dependencies.Environment = []string{"PATH=/captured/child/runtime"}
			request := guiChildProducerRequest(f, source, test.name)
			call := invocation{root: f.root, profile: f.profile, dependencies: f.dependencies, arguments: input.Arguments{Action: "upgrade", AcceptExecutionPolicyRemoval: true}}
			initial := gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: f.profile, Online: "unknown", ExecutionReadiness: "unknown"}
			before := historysnapshot.Tree(t, f.profile)
			reply, result, operationErr := call.executeGUIUpgrade(testcontext.Bounded(t), request, initial)
			if !errors.Is(operationErr, task.ErrRequestConflict) || source.reads != test.sourceReads {
				t.Fatalf("wrong child refusal path: reads=%d want=%d err=%v", source.reads, test.sourceReads, operationErr)
			}
			if source.readFault != nil && !errors.Is(operationErr, source.readFault) {
				t.Fatalf("SDK read fault was discarded: %v", operationErr)
			}
			var want *sourceconflict.SourceConflictDetail
			if test.stage != "" {
				want = &sourceconflict.SourceConflictDetail{Stage: test.stage, Cause: test.cause}
			}
			assertGUIChildProducerTransport(t, call, initial, reply, result, want, test.upgrade)
			assertGUIUpgradeNoEffects(t, f)
			if !reflect.DeepEqual(before, historysnapshot.Tree(t, f.profile)) {
				t.Fatal("child conflict changed profile records")
			}
		})
	}
}

func guiChildProducerRequest(f *upgradeFixture, source *guiChildSourceClient, kind string) guiupgrade.Request {
	request := guiupgrade.Request{Version: 1, Invocation: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Profile: f.profile, Root: f.root, ExpectedRoot: f.rootToken, SavedSource: guiupgrade.Source{Executable: f.oldExecutable, Root: f.root, Context: f.rootToken}, Executable: f.newExecutable, Accepted: true, RuntimePATH: "/captured/child/runtime", PATHSource: "prior_receipt", Deadline: time.Now().Add(time.Minute)}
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

func assertGUIChildProducerTransport(t *testing.T, call invocation, initial, reply gatewayreply.Response, result guiupgrade.Result, want *sourceconflict.SourceConflictDetail, upgrade bool) {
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
	if err := guiupgrade.ValidateSourceConflict(reply.SourceConflict, reply.Failure, reply.NextAction, result.ExitCode); err != nil {
		t.Fatalf("real child produced an invalid detail association: %v", err)
	}
	var serialized gatewayreply.Response
	if err := json.Unmarshal(result.Response, &serialized); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(serialized.SourceConflict, want) {
		t.Fatalf("before-marshal projection lost detail: got=%+v want=%+v", serialized.SourceConflict, want)
	}
	_, decoded, err := guiresult.Decode(call.profile, result, initial, nil)
	if err != nil || decoded.GUIExitCode == nil || *decoded.GUIExitCode != 1 || !reflect.DeepEqual(decoded.SourceConflict, want) {
		t.Fatalf("real child detail did not survive decoder: reply=%+v err=%v", decoded, err)
	}
	if (decoded.Upgrade != nil) != upgrade {
		t.Fatalf("decoder changed child progress boundary: upgrade=%+v want_present=%t", decoded.Upgrade, upgrade)
	}
}

type guiProgressObserver struct {
	progress *guiobservation.GUIUpgradeProgressFacts
	err      error
	calls    int
}

func (o *guiProgressObserver) ObserveGUIUpgradeProgress(context.Context, guiobservation.GUIUpgradeInvocationComparison) (guiobservation.GUIUpgradeInvocationObservation, error) {
	o.calls++
	return guiobservation.GUIUpgradeInvocationObservation{ObservedAt: time.Now().UTC(), State: "observed", Retained: &guiobservation.GUIUpgradeRetainedFacts{SelectedExecutable: "/retained/installation", ScopeMatches: true, SavedSourceMatches: true}, Progress: o.progress}, o.err
}

func TestGatewayUpgradeProgressObservationValidatesReferencesBeforePresentation(t *testing.T) {
	for _, kind := range []string{"valid", "invalid_expected", "invalid_result", "observer_fault"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeFixture(t)
			progress := &guiobservation.GUIUpgradeProgressFacts{RequestDeadline: time.Now().UTC(), ExpectedOperation: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ResultPresent: true, Result: &guiobservation.GUIUpgradeResultSynopsis{ExitCode: 1, HasUpgradeProgress: true, PhaseSupported: true, Phase: "verify_current_installation", OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
			observer := &guiProgressObserver{progress: progress}
			switch kind {
			case "invalid_expected":
				progress.ExpectedOperation = "/private/invalid-op-canary"
			case "invalid_result":
				progress.Result.OperationID = "/private/invalid-op-canary"
			case "observer_fault":
				observer.err = guiupgrade.ErrRecord
			}
			immutable := &guiInvocationObserver{}
			f.dependencies.GUIUpgradeProgress, f.dependencies.GUIUpgradeObserver = observer, immutable
			before := historysnapshot.Tree(t, f.profile)
			var output, diagnostic bytes.Buffer
			code := Run(testcontext.Bounded(t), input.Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveProgress: true}, f.root, true, &output, &diagnostic, f.dependencies)
			assertGUIProgressCommandReply(t, output.Bytes(), code, kind)
			if kind == "valid" {
				output.Reset()
				if humanCode := Run(testcontext.Bounded(t), input.Arguments{Action: "upgrade", Profile: f.profile, Preview: true, ObserveProgress: true}, f.root, false, &output, &diagnostic, f.dependencies); humanCode != 0 || !bytes.Contains(output.Bytes(), []byte("recorded_phase=verify_current_installation")) {
					t.Fatalf("missing human progress: %s exit=%d", output.String(), humanCode)
				}
			}
			if observer.calls == 0 || immutable.calls != 0 {
				t.Fatal("progress mode used immutable-only observer")
			}
			assertGUIUpgradeNoEffects(t, f)
			if !reflect.DeepEqual(before, historysnapshot.Tree(t, f.profile)) {
				t.Fatal("progress command changed profile")
			}
		})
	}
}

func assertGUIProgressCommandReply(t *testing.T, data []byte, code int, kind string) {
	t.Helper()
	var response gatewayreply.Response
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
