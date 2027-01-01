package attachcommand_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

const (
	firstID  = "11111111111111111111111111111111"
	secondID = "22222222222222222222222222222222"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// interactive plays the runner of one interactive task.
type interactive struct {
	t      *testing.T
	store  *taskdir.Store
	td     *taskdir.TaskDir
	permit *taskdir.StartPermit
}

func admit(t *testing.T, takesMessages bool) *interactive {
	t.Helper()
	store, source, _ := lifecyclefixture.NewAppTestTask(t, false)
	request, meta, err := source.PreparedRecords()
	must(t, err)
	brief, err := source.ReadBrief()
	must(t, err)
	request.TaskID = strings.Repeat("f", 32)
	request.RequestedConfig.Interactive = takesMessages
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	must(t, err)
	t.Cleanup(func() { must(t, td.Close()) })
	return &interactive{t: t, store: store, td: td}
}

func (i *interactive) launch() {
	i.t.Helper()
	permit, err := i.td.PrepareStart(0)
	must(i.t, err)
	i.t.Cleanup(func() { must(i.t, permit.Release()) })
	must(i.t, permit.Consume())
	i.permit = permit
}

func (i *interactive) record(event taskinteraction.InteractionEvent) {
	i.t.Helper()
	must(i.t, i.td.RecordInteraction(event))
}

// ready starts a provider that has these abilities and asks one question.
func (i *interactive) ready(able taskinteraction.InteractionCapabilities) {
	i.t.Helper()
	i.launch()
	must(i.t, i.td.RecordStarted(0))
	must(i.t, i.td.BeginInteraction())
	i.record(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn", Capabilities: &able})
	if able.Clarification {
		question := taskinteraction.InteractionQuestion{ID: "color", Text: "Which?", FreeText: true}
		if able.Version == taskinteraction.CurrentVersion {
			question.Choices = []choice.Choice{{Label: "Blue", Value: "b"}, {Label: "Red", Value: "r"}}
		}
		i.record(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "q1", TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{question}}})
	}
}

func (i *interactive) finish() {
	i.t.Helper()
	must(i.t, i.td.WriteRawFiles("", ""))
	must(i.t, i.td.SealInteraction())
	_, err := i.td.Seal(exitrecord.InvocationStarted, 1, "", predicateref.FixturePredicateRef())
	must(i.t, err)
	outcome, cleanup, err := i.td.Finalize(predicateref.FixturePredicateRef())
	if must(i.t, errors.Join(cleanup, err)); outcome == nil {
		i.t.Fatal("no outcome")
	}
	must(i.t, i.permit.Release())
}

func (i *interactive) submit(message taskinteraction.InteractionMessage) {
	i.t.Helper()
	_, err := i.td.SubmitInteractionContext(i.t.Context(), message, nil)
	must(i.t, err)
}

// messages returns what the task's journal holds of each message.
func (i *interactive) messages() (saved []taskinteraction.InteractionMessage) {
	i.t.Helper()
	paths, err := filepath.Glob(filepath.Join(i.td.Dir, "interaction", "*"))
	must(i.t, err)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		must(i.t, err)
		var entry struct {
			Event taskinteraction.InteractionEvent `json:"event"`
		}
		must(i.t, json.Unmarshal(data, &entry))
		if entry.Event.Message != nil {
			saved = append(saved, *entry.Event.Message)
		}
	}
	return saved
}

// leaving is an output whose reader leaves after some answers, so that a watch
// of a task that goes on returns.
type leaving struct {
	bytes.Buffer
	answers int
}

func (l *leaving) Write(line []byte) (int, error) {
	if _, err := l.Buffer.Write(line); err != nil {
		return 0, err
	}
	if bytes.Contains(line, []byte(`"type":"submission"`)) {
		if l.answers--; l.answers == 0 {
			return 0, os.ErrClosed
		}
	}
	return len(line), nil
}

func decode(t *testing.T, output string) (records []record.Record) {
	t.Helper()
	for line := range strings.Lines(output) {
		var sent record.Record
		must(t, json.Unmarshal([]byte(line), &sent))
		records = append(records, sent)
	}
	return records
}

func inputFile(t *testing.T, content string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	must(t, os.WriteFile(path, []byte(content), 0o600))
	source, err := os.Open(path)
	must(t, err)
	t.Cleanup(func() { must(t, source.Close()) })
	return source
}

// send writes these lines to one watch and returns its answers.
func (i *interactive) send(lines ...string) (answers []record.Submission) {
	i.t.Helper()
	stdout := &leaving{answers: len(lines)}
	var stderr bytes.Buffer
	source := inputFile(i.t, strings.Join(lines, "\n")+"\n")
	app.Run([]string{"attach", i.td.TaskID, "--json", "--input", "--root", i.store.Root}, stdout, &stderr, app.Dependencies{Input: source})
	for _, sent := range decode(i.t, stdout.String()) {
		if sent.Type == record.TypeSubmission {
			answers = append(answers, *sent.Submission)
		}
	}
	if len(answers) != len(lines) {
		i.t.Fatalf("%d answers to %d lines: %s", len(answers), len(lines), stdout.String())
	}
	return answers
}

func encoded(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	must(t, err)
	return string(data)
}

// outgoing is one line of input, and what the commands take as arguments.
type outgoing struct {
	Kind      string              `json:"kind"`
	ID        string              `json:"id"`
	RequestID string              `json:"request_id,omitempty"`
	Question  uint64              `json:"question_sequence,omitempty"`
	Answers   map[string][]string `json:"answers,omitempty"`
	Action    string              `json:"action,omitempty"`
	Text      string              `json:"text,omitempty"`
	Author    string              `json:"author,omitempty"`
}

// public is what a sender learns about one message.
type public struct {
	Delivery    *taskinteraction.InteractionDelivery
	Diagnostics []string
	Failure     record.Error
}

func (i *interactive) viaAttach(message outgoing) public {
	i.t.Helper()
	answer := i.send(encoded(i.t, message))[0]
	got := public{Delivery: answer.Delivery}
	for _, diagnostic := range answer.Diagnostics {
		got.Diagnostics = append(got.Diagnostics, diagnostic.Code+": "+diagnostic.Message)
	}
	if answer.Error != nil {
		got.Failure = *answer.Error
	}
	if (answer.Delivery == nil) == (answer.Error == nil) || answer.MessageID != message.ID {
		i.t.Fatalf("answer %+v", answer)
	}
	return got
}

func (i *interactive) viaCommand(message outgoing) public {
	i.t.Helper()
	path := filepath.Join(i.t.TempDir(), "content")
	args := []string{message.Kind, i.td.TaskID, "--json", "--root", i.store.Root, "--id", message.ID}
	if message.Author != "" {
		args = append(args, "--author", message.Author)
	}
	if message.Question != 0 {
		args = append(args, "--question-sequence", strconv.FormatUint(message.Question, 10))
	}
	switch {
	case message.Kind == "steer":
		must(i.t, os.WriteFile(path, []byte(message.Text), 0o600))
		args = append(args, "--brief", path)
	case message.Action != "":
		args = append(args, "--"+message.Action, "--request", message.RequestID)
	default:
		must(i.t, os.WriteFile(path, []byte(encoded(i.t, message.Answers)), 0o600))
		args = append(args, "--answers", path, "--request", message.RequestID)
	}
	var stdout, stderr bytes.Buffer
	app.Run(args, &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		i.t.Fatalf("%v: %s %s", err, stdout.String(), stderr.String())
	}
	got := public{Delivery: response.Delivery}
	for _, diagnostic := range response.Diagnostics {
		got.Diagnostics = append(got.Diagnostics, diagnostic.Code+": "+diagnostic.Message)
	}
	if failure := response.Failure; failure != nil {
		got.Failure = record.Error{Code: failure.Code, ReasonCode: failure.ReasonCode, Stage: failure.Stage, NextAction: failure.NextAction, WinnerMessageID: failure.WinnerMessageID, Message: response.Error}
	}
	return got
}

// comparison sends one message through attach and through a command, to two
// tasks that are alike.
type comparison struct {
	plain       bool
	prepare     func(*interactive)
	message     outgoing
	state, code string
	reason      string
	next        string
	saved       int
}

func (c comparison) run(t *testing.T) {
	t.Parallel()
	direct, attached := admit(t, !c.plain), admit(t, !c.plain)
	c.prepare(direct)
	c.prepare(attached)
	want, got := direct.viaCommand(c.message), attached.viaAttach(c.message)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("attach  %s\ncommand %s", encoded(t, got), encoded(t, want))
	}
	if failure := got.Failure; failure.Code != c.code || failure.ReasonCode != c.reason || failure.NextAction != c.next {
		t.Fatalf("failure %+v", failure)
	}
	saved := attached.messages()
	if !reflect.DeepEqual(saved, direct.messages()) || len(saved) != c.saved {
		t.Fatalf("saved %+v, by the command %+v", saved, direct.messages())
	}
	if c.state == "" {
		return
	}
	// The same message sent through the command afterwards is a repeat.
	if again := attached.viaCommand(c.message); got.Delivery.State != c.state || !reflect.DeepEqual(again.Delivery, got.Delivery) {
		t.Fatalf("delivery %+v, then %+v", got.Delivery, again)
	}
}

func TestAttachAndTheCommandsGiveTheSameResult(t *testing.T) {
	const current = taskinteraction.CurrentVersion
	able := func(version int, clarification, steering bool) func(*interactive) {
		return func(i *interactive) {
			i.ready(taskinteraction.InteractionCapabilities{Version: version, Clarification: clarification, Steering: steering})
		}
	}
	ready := able(current, true, true)
	steer := outgoing{Kind: "steer", ID: firstID, Text: "faster"}
	reply := func(value string) outgoing {
		return outgoing{Kind: "reply", ID: firstID, RequestID: "q1", Answers: map[string][]string{"color": {value}}}
	}
	saved := func(message taskinteraction.InteractionMessage) func(*interactive) {
		return func(i *interactive) { ready(i); i.submit(message) }
	}
	decline := outgoing{Kind: "reply", ID: firstID, RequestID: "q2", Action: "decline"}
	// optional asks one more question, which the provider lets a person refuse or skip.
	optional := func(i *interactive) {
		ready(i)
		i.record(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "q2", TurnID: "turn", Blocking: true, Dismissible: true, Questions: []taskinteraction.InteractionQuestion{{ID: "note", Text: "Anything else?", FreeText: true, Optional: true}}}})
	}
	// again asks the same question a second time, as event 4, once it was settled.
	again := func(i *interactive) {
		ready(i)
		i.record(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "q1", TurnID: "turn"})
		i.record(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "q1", TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Which?", Choices: []choice.Choice{{Label: "Blue", Value: "b"}, {Label: "Red", Value: "r"}}}}}})
	}
	naming := func(question uint64) outgoing {
		message := reply("b")
		message.Question = question
		return message
	}
	steered := saved(taskinteraction.InteractionMessage{ID: firstID, Kind: "steer", Text: "faster", Author: "cli"})
	const stop, correct, later = "stop_and_report", "correct_request", "retry_later"
	for name, test := range map[string]comparison{
		"steer":                        {prepare: ready, message: steer, state: "queued", saved: 1},
		"reply":                        {prepare: ready, message: reply("b"), state: "queued", saved: 1},
		"reply in own words":           {prepare: ready, message: reply("green"), state: "queued", saved: 1},
		"reply to the open question":   {prepare: again, message: naming(4), state: "queued", saved: 1},
		"reply that names no question": {prepare: again, message: reply("b"), state: "queued", saved: 1},
		"late reply":                   {prepare: again, message: naming(2), code: "interaction_request_invalid", reason: "question_replaced", next: correct},
		// Its first copy was accepted, so the sender learns what became of it.
		"repeat after the question was asked again": {prepare: func(i *interactive) {
			ready(i)
			i.submit(taskinteraction.InteractionMessage{ID: firstID, Kind: "reply", RequestID: "q1", Answers: map[string][]string{"color": {"b"}}, Author: "cli"})
			i.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: firstID, State: "unknown"}})
			i.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: firstID, State: "acknowledged"}})
			i.record(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "q1", TurnID: "turn"})
			i.record(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "q1", TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Which?", FreeText: true}}}})
		}, message: naming(2), state: "acknowledged", saved: 1},
		"decline":       {prepare: optional, message: decline, state: "queued", saved: 1},
		"cancel":        {prepare: optional, message: outgoing{Kind: "reply", ID: firstID, RequestID: "q2", Action: "cancel"}, state: "queued", saved: 1},
		"chosen author": {prepare: ready, message: outgoing{Kind: "steer", ID: firstID, Text: "faster", Author: "lead"}, state: "queued", saved: 1},
		"repeat":        {prepare: steered, message: steer, state: "queued", saved: 1},
		"repeat of a message in doubt": {prepare: func(i *interactive) {
			steered(i)
			i.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: firstID, State: "unknown"}})
		}, message: steer, state: "unknown", saved: 1},
		"runner of the previous release": {prepare: able(0, true, true), message: steer, state: "queued", saved: 1},

		"same id, other text": {prepare: steered, message: outgoing{Kind: "steer", ID: firstID, Text: "slower"}, code: "interaction_conflict", next: stop, saved: 1},
		"already answered":    {prepare: saved(taskinteraction.InteractionMessage{ID: secondID, Kind: "reply", RequestID: "q1", Answers: map[string][]string{"color": {"r"}}}), message: reply("b"), code: "interaction_conflict", reason: "request_already_answered", next: stop, saved: 1},
		"label as answer":     {prepare: ready, message: reply("Blue"), code: "interaction_request_invalid", reason: "answer_is_option_label", next: correct},
		"blank answer":        {prepare: ready, message: reply(" "), code: "interaction_request_invalid", reason: "answers_do_not_match", next: correct},
		"decline of a question that needs an answer": {prepare: ready, message: outgoing{Kind: "reply", ID: firstID, RequestID: "q1", Action: "decline"}, code: "interaction_request_invalid", reason: "question_needs_answer", next: correct},
		"answer left out":  {prepare: ready, message: outgoing{Kind: "reply", ID: firstID, RequestID: "q1", Answers: map[string][]string{"other": {"b"}}}, code: "interaction_request_invalid", reason: "answers_do_not_match", next: correct},
		"unknown question": {prepare: ready, message: outgoing{Kind: "reply", ID: firstID, RequestID: "q2", Answers: map[string][]string{"color": {"b"}}}, code: "interaction_request_invalid", next: stop},
		"too large":        {prepare: ready, message: outgoing{Kind: "steer", ID: firstID, Text: strings.Repeat("x", 600<<10)}, code: "interaction_request_invalid", reason: "message_too_large", next: correct},
		"not interactive":  {plain: true, prepare: func(i *interactive) { i.launch(); must(i.t, i.td.RecordStarted(0)) }, message: steer, code: "interaction_unavailable", reason: "task_not_interactive", next: stop},
		"not started":      {prepare: func(*interactive) {}, message: steer, code: "interaction_unavailable", reason: "task_not_started", next: later},
		"provider starting": {prepare: func(i *interactive) {
			i.launch()
			must(i.t, i.td.RecordStarted(0))
			must(i.t, i.td.BeginInteraction())
		}, message: steer, code: "interaction_unavailable", reason: "interaction_not_ready", next: later},
		"not ready":         {prepare: (*interactive).launch, message: steer, code: "interaction_unavailable", reason: "interaction_not_ready", next: later},
		"no answers taken":  {prepare: able(current, false, true), message: reply("b"), code: "interaction_unavailable", reason: "clarification_unsupported", next: stop},
		"no guidance taken": {prepare: able(current, true, false), message: steer, code: "interaction_unavailable", reason: "steering_unsupported", next: stop},
		"ended":             {prepare: func(i *interactive) { ready(i); i.finish() }, message: steer, code: "interaction_closed", next: stop},
	} {
		t.Run(name, test.run)
	}
}

func TestEachLineIsAnsweredInOrderAndABadOneStopsNothing(t *testing.T) {
	task := admit(t, true)
	task.ready(taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Steering: true})
	answers := task.send(
		`{"kind":"steer","id":"`+firstID+`","text":"one"}`,
		`{"kind":"steer"`,
		strings.Repeat("x", 1<<20),
		`{"kind":"steer","id":"`+firstID+`","text":"one"}`,
		`{"kind":"steer","id":"`+secondID+`","text":"two"}`,
	)
	for index, reason := range []string{"", "input_line_invalid", "input_line_too_long", "", ""} {
		answer := answers[index]
		if answer.Line != uint64(index+1) || (answer.Error == nil) != (reason == "") {
			t.Fatalf("answer %d: %+v", index+1, answer)
		}
		if refused := answer.Error; refused != nil && (refused.Code != "invalid_request" || refused.ReasonCode != reason || refused.NextAction != "correct_request" || refused.Stage != "input") {
			t.Errorf("answer %d: %+v", index+1, refused)
		}
	}
	if saved := task.messages(); len(saved) != 2 || saved[0].Text != "one" || saved[1].Text != "two" {
		t.Fatalf("saved %+v", saved)
	}
}

func TestInputIsReadOnlyWhenAskedFor(t *testing.T) {
	task := admit(t, true)
	task.ready(taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Steering: true})
	task.finish()
	before := taskfiles.Snapshot(t, task.store.Root)
	source := inputFile(t, `{"kind":"steer","id":"`+firstID+`","text":"one"}`+"\n")
	var stdout, stderr bytes.Buffer
	if code := app.Run([]string{"attach", task.td.TaskID, "--json", "--root", task.store.Root}, &stdout, &stderr, app.Dependencies{Input: source}); code != 4 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if at, err := source.Seek(0, io.SeekCurrent); err != nil || at != 0 || strings.Contains(stdout.String(), `"submission"`) {
		t.Fatalf("read %d bytes, %v", at, err)
	}
	if after := taskfiles.Snapshot(t, task.store.Root); !reflect.DeepEqual(after, before) {
		t.Fatal("a watch without --input changed the store")
	}
}

func TestInputThatCannotBeReadIsRefusedBeforeTheWatch(t *testing.T) {
	task := admit(t, true)
	device, err := os.Open("/dev/zero")
	must(t, err)
	defer func() { must(t, device.Close()) }()
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"attach", task.td.TaskID, "--json", "--input", "--root", task.store.Root}, &stdout, &stderr, app.Dependencies{Input: device})
	records := decode(t, stdout.String())
	if code != 2 || len(records) != 1 || records[0].Error == nil {
		t.Fatalf("exit %d: %s", code, stdout.String())
	}
	if refused := records[0].Error; refused.Code != "invalid_request" || refused.ReasonCode != "input_unsupported" || refused.NextAction != "correct_request" {
		t.Fatalf("%+v", refused)
	}
}

// Without its own stage, a broken input would look like a broken task record.
func TestInputThatBreaksIsToldApartFromTheTask(t *testing.T) {
	task := admit(t, true)
	source, err := os.OpenFile(filepath.Join(t.TempDir(), "input"), os.O_CREATE|os.O_WRONLY, 0o600)
	must(t, err)
	defer func() { must(t, source.Close()) }()
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"attach", task.td.TaskID, "--json", "--input", "--root", task.store.Root}, &stdout, &stderr, app.Dependencies{Input: source})
	records := decode(t, stdout.String())
	last := records[len(records)-1]
	if code != 1 || last.Error == nil || last.Error.Code != "observation_failed" || last.Error.Stage != "input" || last.Cursor == "" {
		t.Fatalf("exit %d, %+v, error %+v", code, last, last.Error)
	}
}

const processArguments = "ATTACH_TEST_ARGUMENTS"

// TestAttachProcess is the body of a child process. It is inert in a normal run.
func TestAttachProcess(t *testing.T) {
	arguments := os.Getenv(processArguments)
	if arguments == "" {
		t.Skip("runs only as a child process")
	}
	go func() {
		// The parent holds the other end of this pipe. It closes when the
		// parent is done with this process, or gone.
		if _, err := io.Copy(io.Discard, os.NewFile(3, "lifeline")); err != nil {
			os.Exit(8)
		}
		os.Exit(9)
	}()
	os.Exit(app.Run(strings.Split(arguments, "\n"), os.Stdout, os.Stderr, app.Dependencies{Input: os.Stdin}))
}

type process struct {
	t       *testing.T
	command *exec.Cmd
	stdin   io.WriteCloser
	records *bufio.Scanner
}

func (i *interactive) process() *process {
	i.t.Helper()
	executable, err := os.Executable()
	must(i.t, err)
	inherited, lifeline, err := os.Pipe()
	must(i.t, err)
	command := exec.Command(executable, "-test.run=^TestAttachProcess$")
	i.t.Cleanup(func() {
		must(i.t, lifeline.Close())
		if command.Process != nil && command.ProcessState == nil {
			i.t.Logf("a watcher was left behind: %v", command.Wait())
		}
	})
	command.Env = append(os.Environ(), processArguments+"="+strings.Join([]string{"attach", i.td.TaskID, "--json", "--input", "--root", i.store.Root}, "\n"))
	command.Stderr = os.Stderr
	command.ExtraFiles = []*os.File{inherited}
	stdin, stdinErr := command.StdinPipe()
	stdout, stdoutErr := command.StdoutPipe()
	// Start or the cleanup's Wait closes both pipes, also when one is missing.
	must(i.t, errors.Join(stdinErr, stdoutErr, command.Start(), inherited.Close()))
	records := bufio.NewScanner(stdout)
	records.Buffer(nil, 2*record.MaxBytes)
	return &process{t: i.t, command: command, stdin: stdin, records: records}
}

func (p *process) next(kind record.Type) record.Record {
	p.t.Helper()
	for p.records.Scan() {
		if sent := decode(p.t, p.records.Text())[0]; sent.Type == kind {
			return sent
		}
	}
	p.t.Fatalf("no %s record: %v", kind, p.records.Err())
	return record.Record{}
}

func TestTwoWatchersAnswerOneQuestion(t *testing.T) {
	task := admit(t, true)
	task.ready(taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Clarification: true, Steering: true})
	watchers := map[string]*process{firstID: task.process(), secondID: task.process()}
	for _, watcher := range watchers {
		watcher.next(record.TypeQuestion)
	}
	for id, watcher := range watchers {
		_, err := io.WriteString(watcher.stdin, `{"kind":"reply","id":"`+id+`","request_id":"q1","answers":{"color":["b"]}}`+"\n")
		must(t, err)
	}
	winner, loser := "", ""
	var lost *record.Error
	for id, watcher := range watchers {
		answer := watcher.next(record.TypeSubmission).Submission
		if answer.Delivery != nil {
			winner += id
		} else {
			loser, lost = loser+id, answer.Error
		}
	}
	if len(winner) != 32 || len(loser) != 32 || lost.ReasonCode != "request_already_answered" || lost.WinnerMessageID != winner {
		t.Fatalf("winner %q, loser %q, %+v", winner, loser, lost)
	}
	if saved := task.messages(); len(saved) != 1 || saved[0].ID != winner {
		t.Fatalf("saved %+v", saved)
	}
	// One watcher stops typing and the other keeps its pipe open. Both see the end.
	must(t, watchers[winner].stdin.Close())
	task.finish()
	for _, watcher := range watchers {
		watcher.next(record.TypeEnd)
		var exited *exec.ExitError
		if err := watcher.command.Wait(); !errors.As(err, &exited) || exited.ExitCode() != 4 {
			t.Fatalf("exit %v", err)
		}
	}
}
