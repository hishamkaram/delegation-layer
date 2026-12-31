package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteinteraction"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	tasksuccessorrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestInteractionCommandArguments(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, args := range [][]string{
		{"dispatch", "--budget", "1m", "--provider", "codex:exec", "--cwd", "/workspace", "--brief", "/brief", "--interactive", "--json"},
		{"preflight", "--budget", "1m", "--provider", "claude:print", "--cwd", "/workspace", "--interactive", "--json"},
		{"continue", "--budget", "1m", "--task", id, "--interactive", "--json"},
	} {
		parsed, err := ParseArguments(args)
		if err != nil || !parsed.Config.Interactive {
			t.Fatalf("interaction not parsed: %+v %v", parsed, err)
		}
	}
	reply, err := ParseArguments([]string{"reply", id, "--request", "question-1", "--answers", "answers.json", "--id", id, "--json"})
	if err != nil || reply.RequestID != "question-1" || reply.MessageID != id {
		t.Fatalf("reply: %+v %v", reply, err)
	}
	events, err := ParseArguments([]string{"events", id, "--after", "100", "--watch", "3s", "--json"})
	if err != nil || events.After != 100 || events.Watch != 3*time.Second {
		t.Fatalf("events: %+v %v", events, err)
	}
	for _, args := range [][]string{
		{"reply", id, "--request", "question", "--answers", "a.json"},
		{"reply", id, "--id", id, "--answers", "a.json"},
		{"steer", id, "--id", id},
		{"steer", id, "--brief", "/brief", "--id", "invalid"},
		{"events", id, "--after", "-1"},
		{"events", id, "--watch", "-1s"},
	} {
		if _, err := ParseArguments(args); err == nil {
			t.Fatalf("invalid command accepted: %v", args)
		}
	}
}

func TestAReplyTakesExactlyOneAnswerOrDismissal(t *testing.T) {
	id := strings.Repeat("a", 32)
	reply := []string{"reply", id, "--request", "question", "--id", id}
	for _, action := range []string{"decline", "cancel"} {
		parsed, err := ParseArguments(slices.Concat(reply, []string{"--" + action}))
		if err != nil || parsed.Dismissal != action || parsed.Answers != "" {
			t.Fatalf("%s: %+v %v", action, parsed, err)
		}
	}
	for _, args := range [][]string{
		reply,
		slices.Concat(reply, []string{"--decline=false"}),
		slices.Concat(reply, []string{"--decline", "--cancel"}),
		slices.Concat(reply, []string{"--decline", "--answers", "a.json"}),
		{"reply", id, "--id", id, "--decline"},
		{"steer", id, "--id", id, "--brief", "/brief", "--decline"},
	} {
		if _, err := ParseArguments(args); err == nil {
			t.Fatalf("invalid command accepted: %v", args)
		}
	}
}

func TestInteractionContinuationKeepsOrReplacesTheMode(t *testing.T) {
	for _, tc := range []struct{ predecessor, override, omitted, want bool }{
		{predecessor: false, omitted: true, want: false},
		{predecessor: true, omitted: true, want: true},
		{predecessor: false, override: true, want: true},
		{predecessor: true, override: true, want: true},
		{predecessor: false, override: false, want: false},
		{predecessor: true, override: false, want: false},
	} {
		got := tasksuccessorrequest.ContinuationConfig(taskrequest.TaskConfig{Interactive: tc.predecessor, Permission: "read-only", Model: "chosen"}, taskrequest.TaskConfig{Interactive: tc.override}, tc.omitted)
		if got.Interactive != tc.want || got.Model != "chosen" || got.Permission != "read-only" {
			t.Fatalf("%+v: continuation config = %+v", tc, got)
		}
	}
}

func TestDispatchRequestCarriesAnOmittedMode(t *testing.T) {
	for _, omitted := range []bool{false, true} {
		if got := dispatchRequest(Arguments{Values: commandinput.Values{InteractionOmitted: omitted}}, Dependencies{}); got.InteractionOmitted != omitted {
			t.Fatalf("omitted=%t became %t", omitted, got.InteractionOmitted)
		}
	}
}

func newAppInteractiveTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskdir.StartPermit) {
	t.Helper()
	store, td, permit := newReadyInteractiveTask(t)
	if err := td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "question", TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose", Options: []string{"Blue", "Red"}}}}}); err != nil {
		t.Fatal(err)
	}
	return store, td, permit
}

// newReadyInteractiveTask has a ready provider that asked nothing yet.
func newReadyInteractiveTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskdir.StartPermit) {
	t.Helper()
	store, td, permit := newStartingInteractiveTask(t)
	if err := td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn", Capabilities: &taskinteraction.InteractionCapabilities{Clarification: true}}); err != nil {
		t.Fatal(err)
	}
	return store, td, permit
}

// newStartingInteractiveTask has a started provider that is not ready yet.
func newStartingInteractiveTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskdir.StartPermit) {
	t.Helper()
	store, source, _ := lifecyclefixture.NewAppTestTask(t, false)
	req, meta, err := source.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	brief, err := source.ReadBrief()
	if err != nil {
		t.Fatal(err)
	}
	if err = source.Close(); err != nil {
		t.Fatal(err)
	}
	req.TaskID = strings.Repeat("f", 32)
	req.RequestedConfig.Interactive = true
	meta.TaskID = req.TaskID
	meta.RequestedConfig = req.RequestedConfig
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	for _, fn := range []func() error{func() error { return td.RecordStarted(0) }, td.BeginInteraction} {
		if err = fn(); err != nil {
			t.Fatal(err)
		}
	}
	return store, td, permit
}

func TestInteractionCollectionReturnsQuestionAndReplyIsIdempotent(t *testing.T) {
	store, td, _ := newAppInteractiveTask(t)
	result := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID, Watch: time.Minute}}, storeDependencies{})
	if result.code != 3 || result.err != nil || result.response.Pending == nil || result.response.Pending.Kind != "interaction" {
		t.Fatalf("question not returned: %+v", result)
	}
	file := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, file, []byte(`{"color":["Blue"]}`))
	args := Arguments{Values: commandinput.Values{Command: "reply", Root: store.Root, TaskID: td.TaskID, MessageOptions: commandinput.MessageOptions{RequestID: "question", MessageID: strings.Repeat("b", 32), Answers: file}}}
	first := interactionCommand(args, storeDependencies{})
	second := interactionCommand(args, storeDependencies{})
	if first.err != nil || second.err != nil || first.response.Delivery == nil || second.response.Delivery.State != "queued" {
		t.Fatalf("reply/replay: %+v %+v", first, second)
	}
	testfile.Write(t, file, []byte(`{"color":["Red"]}`))
	conflict := interactionCommand(args, storeDependencies{})
	if !errors.Is(conflict.err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("changed content not rejected: %+v", conflict)
	}
}

func TestLateAnswerIsToldWhichMessageWon(t *testing.T) {
	store, td, _ := newAppInteractiveTask(t)
	file := filepath.Join(t.TempDir(), "answers.json")
	testfile.Write(t, file, []byte(`{"color":["Blue"]}`))
	winner := strings.Repeat("b", 32)
	args := Arguments{Values: commandinput.Values{Command: "reply", Root: store.Root, TaskID: td.TaskID, MessageOptions: commandinput.MessageOptions{RequestID: "question", MessageID: winner, Answers: file}}}
	if first := interactionCommand(args, storeDependencies{}); first.err != nil || first.response.Failure != nil {
		t.Fatalf("first answer: %+v", first)
	}
	args.MessageID = strings.Repeat("c", 32)
	late := interactionCommand(args, storeDependencies{})
	failure := late.response.Failure
	if late.code != 2 || late.response.Delivery != nil || failure == nil || failure.WinnerMessageID != winner || failure.Code != "interaction_conflict" || failure.ReasonCode != "request_already_answered" || failure.NextAction != "stop_and_report" {
		t.Fatalf("late answer: %+v failure=%+v", late, failure)
	}
}

// The live controls tell a turn that ended first from any other refusal by these
// words (ENDED in scripts/acceptance/native/dialogue.py).
func TestMessageAfterTheTurnEndedNamesTheEnd(t *testing.T) {
	store, td, _ := newReadyInteractiveTask(t)
	if err := td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "closed"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "guidance.txt")
	testfile.Write(t, file, []byte("Look at latency"))
	late := interactionCommand(Arguments{Values: commandinput.Values{Command: "steer", Root: store.Root, TaskID: td.TaskID, Brief: file, MessageOptions: commandinput.MessageOptions{MessageID: strings.Repeat("b", 32)}}}, storeDependencies{})
	if late.code != 2 || late.response.Delivery != nil || late.response.Error != "task interaction has ended" {
		t.Fatalf("late guidance: %+v", late)
	}
}

func TestRemoteLateAnswerIsToldWhichMessageWon(t *testing.T) {
	store, td, _ := newAppInteractiveTask(t)
	submit := func(id string) controlresponse.Envelope {
		t.Helper()
		message := &taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "question", Author: "lead", Answers: map[string][]string{"color": {"Blue"}}}
		response := remoteinteraction.Submit(t.Context(), remoteprotocol.Request{Operation: remoteprotocol.Reply, Root: store.Root, TaskID: td.TaskID, Control: &remoteprotocol.Control{ID: id, Message: message}}, remoteprotocol.Response{}, storeDependencies{}.openContext, remoteview.Encode)
		var envelope controlresponse.Envelope
		if response.Failure != nil {
			t.Fatalf("remote reply: %+v", response.Failure)
		}
		if err := json.Unmarshal(response.Envelope, &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope
	}
	winner := strings.Repeat("b", 32)
	first := submit(winner)
	// This fixture's ready event names no version, as the previous release's does.
	if first.Delivery == nil || len(first.Diagnostics) != 1 || first.Diagnostics[0].Code != "author_not_recorded" {
		t.Fatalf("first answer: %+v", first)
	}
	if late := submit(strings.Repeat("c", 32)); late.Delivery != nil || late.Error == "" || late.Failure == nil || late.Failure.WinnerMessageID != winner {
		t.Fatalf("late answer: %+v", late)
	}
}

func TestAnswerWithAnOptionLabelIsToldToSendTheValue(t *testing.T) {
	fixture := remoteInteractiveBoundaryFixture(t)
	request := taskinteraction.InteractionRequest{ID: "question", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "speed", Text: "Choose", FreeText: true, Choices: []choice.Choice{{Label: "Fast", Value: "opt-7"}}}}}
	if err := fixture.td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request}); err != nil {
		t.Fatal(err)
	}
	file, id := filepath.Join(t.TempDir(), "answers.json"), strings.Repeat("b", 32)
	testfile.Write(t, file, []byte(`{"speed":["Fast"]}`))
	local := interactionCommand(Arguments{Values: commandinput.Values{Command: "reply", Root: fixture.store.Root, TaskID: fixture.td.TaskID, MessageOptions: commandinput.MessageOptions{RequestID: "question", MessageID: id, Answers: file}}}, storeDependencies{}).response
	message := &taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "question", Author: "lead", Answers: map[string][]string{"speed": {"Fast"}}}
	response := remoteinteraction.Submit(t.Context(), remoteprotocol.Request{Operation: remoteprotocol.Reply, Root: fixture.store.Root, TaskID: fixture.td.TaskID, Control: &remoteprotocol.Control{ID: id, Message: message}}, remoteprotocol.Response{}, storeDependencies{}.openContext, remoteview.Encode)
	var remote controlresponse.Envelope
	if err := json.Unmarshal(response.Envelope, &remote); err != nil {
		t.Fatal(err)
	}
	for surface, refused := range map[string]controlresponse.Envelope{"local": local, "remote": remote} {
		failure := refused.Failure
		if refused.Delivery != nil || failure == nil || failure.Code != "interaction_request_invalid" || failure.ReasonCode != "answer_is_option_label" || failure.NextAction != "correct_request" || !strings.Contains(refused.Error, "send its value") {
			t.Errorf("%s: error=%q failure=%+v", surface, refused.Error, failure)
		}
	}
}

func TestInteractionJournalCannotHideTerminalOutcome(t *testing.T) {
	store, td, permit := newAppInteractiveTask(t)
	if err := td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if err := td.SealInteraction(); err != nil {
		t.Fatal(err)
	}
	if _, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
	outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if outcome == nil || errors.Join(cleanup, err) != nil {
		t.Fatalf("fixture publication: %v %v", cleanup, err)
	}
	testfile.Write(t, filepath.Join(td.Dir, "interaction", "00000000000000000001.json"), []byte("corrupt optional live journal"))
	result := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, storeDependencies{})
	if result.err != nil || result.response.Outcome == nil || result.response.Outcome.Verdict != outcome.Verdict {
		t.Fatalf("journal hid winner: %+v", result)
	}
	observed := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if observed.err != nil || observed.response.Outcome == nil || observed.response.Outcome.Verdict != outcome.Verdict {
		t.Fatalf("status journal hid winner: %+v", observed)
	}
}

func TestInteractionEventPageFitsCompleteResponse(t *testing.T) {
	_, td, _ := newAppInteractiveTask(t)
	for index := range 3 {
		_, err := td.SubmitInteraction(taskinteraction.InteractionMessage{ID: fmt.Sprintf("%032x", index), Kind: "reply", RequestID: "question", Answers: map[string][]string{"color": {"Blue"}}})
		if index == 0 && err != nil {
			t.Fatal(err)
		}
		// Only one answer may target the pending batch; later IDs must conflict.
		if index > 0 && !errors.Is(err, taskinteraction.ErrInteractionConflict) {
			t.Fatalf("competing reply accepted: %v", err)
		}
	}
	request := taskinteraction.InteractionRequest{ID: "large", TurnID: "turn", Questions: []taskinteraction.InteractionQuestion{{ID: "long", Text: strings.Repeat("x", 200*1024), FreeText: true}}}
	if err := td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request}); err != nil {
		t.Fatal(err)
	}
	response := controlresponse.New("events")
	if err := taskview.FillInteraction(&response, td); err != nil {
		t.Fatal(err)
	}
	events, cursor, err := td.InteractionEvents(0)
	if err != nil {
		t.Fatal(err)
	}
	response.Events = events
	response.Cursor = &cursor
	var buffer bytes.Buffer
	if err = responsejson.WriteResponse(&buffer, "events", &response, nil); err != nil {
		t.Fatalf("valid state/page not encodable: %v", err)
	}
	if buffer.Len() > controlrecord.MaxControlRecordSize {
		t.Fatalf("response too large: %d", buffer.Len())
	}
}

func TestInteractionHumanOutputIncludesQuestionsReceiptsAndCursor(t *testing.T) {
	cursor := uint64(3)
	delivery := taskinteraction.InteractionDelivery{MessageID: strings.Repeat("a", 32), State: "sent"}
	response := controlresponse.New("events")
	response.Cursor = &cursor
	response.Delivery = &delivery
	response.InteractionProvider = "opencode:run"
	response.Interaction = &taskinteraction.InteractionState{TurnID: "turn", PendingRequests: []taskinteraction.InteractionRequest{{ID: "request", Dismissible: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose a color", Options: []string{"Blue", "Red"}, Multiple: true, Optional: true, MinChoices: 1, MaxChoices: 2}}}}, UnansweredRequests: []taskinteraction.InteractionRequest{{ID: "left-open", Questions: []taskinteraction.InteractionQuestion{{ID: "mode", Text: "Choose a mode", Choices: []choice.Choice{{Label: "Fast mode", Value: "opt-7"}}}}}}}
	response.Events = []taskinteraction.InteractionEvent{
		{Sequence: 1, Kind: "message", Message: &taskinteraction.InteractionMessage{ID: strings.Repeat("b", 32), Kind: "steer", Text: "old"}},
		{Sequence: 2, Kind: "message", Message: &taskinteraction.InteractionMessage{ID: delivery.MessageID, Kind: "steer", Text: "new", Author: "lead"}},
		{Sequence: 3, Kind: "delivery", Delivery: &delivery},
	}
	var output bytes.Buffer
	if err := responsehuman.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`turn_id="turn"`, `request="request" blocking=false dismissible=true asked_by="opencode:run"`, `question="color"`, `optional=true min_choices=1 max_choices=2`, `text="Choose a color"`, `options=["Blue" "Red"]`, `state=sent`, `event={`, `"message_id":"` + delivery.MessageID + `"`, `cursor=3`, `unanswered_request="left-open"`, `choice label="Fast mode" value="opt-7"`, `message_id="` + delivery.MessageID + `" author="lead"`, `message_id="` + strings.Repeat("b", 32) + `" author="unknown author"`} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("human response omitted %q: %s", want, output.String())
		}
	}
}
