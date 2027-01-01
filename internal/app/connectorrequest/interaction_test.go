package connectorrequest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

func interactiveConnectorFixture(t *testing.T) *connectorfixture.State {
	t.Helper()
	f := connectorfixture.Open(t)
	request, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("f", 32)
	request.RequestedConfig.Interactive = true
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	td, err := f.Store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := permit.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, td.BeginInteraction, func() error {
		return td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn", Capabilities: &taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Clarification: true, Steering: true}})
	}, func() error {
		return td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "question", TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose", Options: []string{"Blue", "Red"}}}}})
	}} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	f.Task, f.Request = td, request
	return f
}

func TestGuardedInteractionReplySteerEventsAndExactLogsUseCanonicalTask(t *testing.T) {
	f := interactiveConnectorFixture(t)
	answers := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, answers, []byte(`{"color":["Blue"]}`))
	first, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", strings.Repeat("a", 32))
	assertGuardedDelivery(t, first, code, strings.Repeat("a", 32))
	replay, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", strings.Repeat("a", 32))
	assertGuardedDelivery(t, replay, code, strings.Repeat("a", 32))
	brief := filepath.Join(t.TempDir(), "guidance.txt")
	testfile.Write(t, brief, []byte("continue with the existing task"))
	steered, code := f.Public(t, invoke, "steer", f.Request.TaskID, "--brief", brief, "--id", strings.Repeat("b", 32))
	assertGuardedDelivery(t, steered, code, strings.Repeat("b", 32))
	if err := f.Task.WriteRawFiles(string([]byte{'a', 0xff, 0, 'z'}), ""); err != nil {
		t.Fatal(err)
	}
	before := taskfiles.Snapshot(t, f.Task.Dir)
	events, code := f.Public(t, invoke, "events", f.Request.TaskID, "--after", "0")
	if code != 0 || events.TaskRead == nil || events.TaskRead.Events == nil || events.Cursor == nil || len(*events.TaskRead.Events) < 4 {
		t.Fatalf("guarded events lost bounded journal: %+v exit=%d", events, code)
	}
	logs, code := f.Public(t, invoke, "logs", f.Request.TaskID, "--stream", "stdout", "--offset", "1", "--limit", "2")
	if code != 0 || logs.TaskRead == nil || logs.TaskRead.LogRange == nil || !bytes.Equal(logs.TaskRead.LogRange.Data, []byte{0xff, 0}) {
		t.Fatalf("guarded log bytes changed: %+v exit=%d", logs, code)
	}
	if after := taskfiles.Snapshot(t, f.Task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("guarded reads changed canonical task records")
	}
	if _, err := f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interaction journey enqueued task: %v", err)
	}
}

func assertGuardedDelivery(t *testing.T, response controlresponse.Envelope, code int, id string) {
	t.Helper()
	if code != 0 || response.Delivery == nil || response.Delivery.MessageID != id || response.Delivery.State != "queued" {
		t.Fatalf("guarded inbox did not preserve idempotent delivery: %+v exit=%d", response, code)
	}
}

// The Gateway sees only labels. "Fast" is the first option's label and the
// second one's value, so accepting it would choose the option not meant.
func TestGatewayCannotAnswerAQuestionItSawWithoutValues(t *testing.T) {
	f := interactiveConnectorFixture(t)
	choices := []choice.Choice{{Label: "Fast", Value: "slow-id"}, {Label: "Slow", Value: "Fast"}}
	if err := f.Task.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "valued", TurnID: "turn", Questions: []taskinteraction.InteractionQuestion{{ID: "mode", Text: "Choose", Choices: choices}}}}); err != nil {
		t.Fatal(err)
	}
	answers := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, answers, []byte(`{"mode":["Fast"]}`))
	before := taskfiles.Snapshot(t, f.Task.Dir)
	refused, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "valued", "--answers", answers, "--id", strings.Repeat("a", 32))
	if code == 0 || refused.Delivery != nil || refused.Failure == nil || refused.Failure.Code != "interaction_request_invalid" || refused.Failure.ReasonCode != "option_values_not_shown" {
		t.Fatalf("ambiguous label was not refused: %+v failure=%+v exit=%d", refused, refused.Failure, code)
	}
	if after := taskfiles.Snapshot(t, f.Task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("refused answer changed the task")
	}
}

// A provider may ask again under a resolved request's ID. Repeating an accepted
// reply recovers its receipt whatever is asked now.
func TestGatewayRepeatKeepsItsReceiptAfterTheQuestionIsAskedAgainWithValues(t *testing.T) {
	f := interactiveConnectorFixture(t)
	answers := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, answers, []byte(`{"color":["Blue"]}`))
	id := strings.Repeat("a", 32)
	first, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	assertGuardedDelivery(t, first, code, id)
	again := taskinteraction.InteractionRequest{ID: "question", TurnID: "turn", Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose", Choices: []choice.Choice{{Label: "Blue", Value: "b"}}}}}
	for _, event := range []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: "question"}, {Kind: "request", Request: &again}} {
		if err := f.Task.RecordInteraction(event); err != nil {
			t.Fatal(err)
		}
	}
	repeated, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	assertGuardedDelivery(t, repeated, code, id)
}

func TestGuardedInteractionConflictReturnsTypedSafeFailure(t *testing.T) {
	f := interactiveConnectorFixture(t)
	answers := filepath.Join(t.TempDir(), "private-answers.json")
	testfile.Write(t, answers, []byte(`{"color":["Blue"]}`))
	id := strings.Repeat("a", 32)
	first, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	assertGuardedDelivery(t, first, code, id)
	testfile.Write(t, answers, []byte(`{"color":["Red"]}`))
	refused, code := f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	if code == 0 || refused.Failure == nil || refused.Failure.Code != "interaction_conflict" || refused.Delivery != nil {
		t.Fatalf("changed reply did not return typed conflict: %+v exit=%d", refused, code)
	}
	if strings.Contains(refused.Error, answers) || strings.Contains(refused.Error, "Red") {
		t.Fatalf("guarded error exposed private input: %q", refused.Error)
	}
}

func gatewayReply(t *testing.T, f *connectorfixture.State) func(id string) (controlresponse.Envelope, int) {
	t.Helper()
	answers := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, answers, []byte(`{"color":["Blue"]}`))
	return func(id string) (controlresponse.Envelope, int) {
		return f.Public(t, invoke, "reply", f.Request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	}
}

func TestLateGatewayAnswerHidesTheWinnerItsClientRejects(t *testing.T) {
	f := interactiveConnectorFixture(t)
	reply := gatewayReply(t, f)
	first, code := reply(strings.Repeat("a", 32))
	assertGuardedDelivery(t, first, code, strings.Repeat("a", 32))
	late, code := reply(strings.Repeat("b", 32))
	if code == 0 || late.Failure == nil {
		t.Fatalf("late guarded answer accepted: %+v exit=%d", late, code)
	}
	want := failureview.Failure{Code: "interaction_conflict", ReasonCode: "request_already_answered", Stage: "observe", NextAction: "stop_and_report"}
	if !reflect.DeepEqual(*late.Failure, want) {
		t.Fatalf("late guarded answer: %+v", *late.Failure)
	}
}

func TestGatewayMessagesAreLabelledInTheJournalAndNotInItsEvents(t *testing.T) {
	f := interactiveConnectorFixture(t)
	first, code := gatewayReply(t, f)(strings.Repeat("a", 32))
	assertGuardedDelivery(t, first, code, strings.Repeat("a", 32))
	stored, _, err := f.Task.InteractionEvents(0)
	if err != nil || stored[len(stored)-1].Message == nil || stored[len(stored)-1].Message.Author != author.Gateway {
		t.Fatalf("stored events = %+v, %v; want the gateway label", stored, err)
	}
	events, code := f.Public(t, invoke, "events", f.Request.TaskID, "--after", "0")
	if code != 0 || events.TaskRead == nil || events.TaskRead.Events == nil {
		t.Fatalf("guarded events: %+v exit=%d", events, code)
	}
	for _, event := range *events.TaskRead.Events {
		if event.Message != nil && event.Message.Author != "" || event.Capabilities != nil && event.Capabilities.Version != 0 {
			t.Fatalf("event has a field that installed Gateways reject: %+v", event)
		}
	}
}

func TestGuardedInteractionOriginReadFaultReturnsSafeTypedFailure(t *testing.T) {
	f := connectorfixture.Open(t)
	privatePath := filepath.Join(t.TempDir(), "private-origin.json")
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"steer", f.Request.TaskID, "--id", strings.Repeat("a", 32), "--brief", privatePath, "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--expected-origin", privatePath, "--json"}, &stdout, &stderr, connectorDependencies())
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("structured failure missing: exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code == 0 || response.Failure == nil || response.Failure.Code != "observation_failed" || strings.Contains(response.Error, privatePath) {
		t.Fatalf("origin read fault leaked input or lost typed category: %+v", response)
	}
}

// A guarded command names the value to correct. It never blames a healthy
// task's records, or another reply, for it.
func TestAGuardedRefusalNamesItsOwnCause(t *testing.T) {
	f := interactiveConnectorFixture(t)
	first, other := filepath.Join(t.TempDir(), "first.txt"), filepath.Join(t.TempDir(), "other.txt")
	testfile.Write(t, first, []byte("first"))
	testfile.Write(t, other, []byte("other"))
	id := strings.Repeat("b", 32)
	steered, code := f.Public(t, invoke, "steer", f.Request.TaskID, "--brief", first, "--id", id)
	assertGuardedDelivery(t, steered, code, id)
	foreign := *f
	foreign.RootToken = strings.Repeat("a", 64)
	const anotherRoot = "not the one that --expected-root names"
	for name, test := range map[string]struct {
		state *connectorfixture.State
		argv  []string
		code  string
		want  string
	}{
		"events of another root": {&foreign, []string{"events", f.Request.TaskID}, "task_evidence_invalid", anotherRoot},
		"logs of another root":   {&foreign, []string{"logs", f.Request.TaskID}, "task_evidence_invalid", anotherRoot},
		"steer in another root":  {&foreign, []string{"steer", f.Request.TaskID, "--brief", first, "--id", id}, "task_evidence_invalid", anotherRoot},
		"reused message ID":      {f, []string{"steer", f.Request.TaskID, "--brief", other, "--id", id}, "interaction_conflict", "This message ID already belongs to"},
		"cursor past the end":    {f, []string{"events", f.Request.TaskID, "--after", "99"}, "interaction_request_invalid", "past the last saved event"},
		"absent task":            {f, []string{"events", strings.Repeat("9", 32)}, "task_not_found", "no task with the given ID"},
	} {
		t.Run(name, func(t *testing.T) {
			refused, exit := test.state.Public(t, invoke, test.argv...)
			if exit == 0 || refused.Failure == nil || refused.Failure.Code != test.code || !strings.Contains(refused.Error, test.want) {
				t.Fatalf("exit=%d failure=%+v error=%q", exit, refused.Failure, refused.Error)
			}
		})
	}
}
