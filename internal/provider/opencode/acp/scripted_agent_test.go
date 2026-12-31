package acp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// acpScriptStep waits for one input line that contains Await, then prints Send.
// ID in Send becomes the native ID of that line.
type acpScriptStep struct {
	Await string
	Send  []string
}

const acpScriptID = `"id":"AWAITED"`

// TestACPScriptHelper is a finite ACP agent. It refuses any input that differs
// from its script, so a missing or extra answer fails the task.
func TestACPScriptHelper(_ *testing.T) {
	path := os.Getenv("DELEGATE_ACP_SCRIPT")
	if path == "" {
		return
	}
	if err := playACPScript(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(41)
	}
	os.Exit(0)
}

func playACPScript(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var steps []acpScriptStep
	if err = json.Unmarshal(data, &steps); err != nil {
		return err
	}
	input := bufio.NewReader(os.Stdin)
	for _, step := range steps {
		line, readErr := input.ReadString('\n')
		if readErr != nil || !strings.Contains(line, step.Await) {
			return fmt.Errorf("want %s, got %q: %w", step.Await, line, readErr)
		}
		var awaited struct {
			ID json.RawMessage `json:"id"`
		}
		if err = json.Unmarshal([]byte(line), &awaited); err != nil {
			return err
		}
		for _, output := range step.Send {
			if _, err = fmt.Println(strings.ReplaceAll(output, acpScriptID, `"id":`+string(awaited.ID))); err != nil {
				return err
			}
		}
	}
	if rest, err := io.ReadAll(input); err != nil || len(rest) != 0 {
		return fmt.Errorf("input after the last step %q: %w", rest, err)
	}
	return nil
}

// interactiveRun is one interactive task under the real runner and inbox.
type interactiveRun struct {
	t      *testing.T
	td     *taskdir.TaskDir
	result chan outcome.Result
}

// startInteractiveRun plays after once the prompt arrived.
func startInteractiveRun(t *testing.T, budget time.Duration, prompted []string, after ...acpScriptStep) *interactiveRun {
	t.Helper()
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	setup, _ := exchange.setup()
	setup = steerable(setup, acpSteeringMeta)
	steps := append([]acpScriptStep{
		{Await: `"method":"initialize"`, Send: setup[:1]},
		{Await: `"method":"session/new"`, Send: setup[1:2]},
		{Await: `"method":"session/set_config_option"`, Send: setup[2:]},
		{Await: `"method":"session/prompt"`, Send: prompted},
	}, after...)
	data, err := json.Marshal(steps)
	acpProjectRequire(t, err)
	script := filepath.Join(t.TempDir(), "script.json")
	acpProjectRequire(t, os.WriteFile(script, data, 0o600))
	td, permit, plan, request := acpRunnerTask(t, NewInteractiveInterpreter(opconfig.ModeReadOnly), "TestACPScriptHelper", "DELEGATE_ACP_SCRIPT="+script, func(_ *taskdir.Store, request *taskspec.TaskRecord) {
		request.RequestedConfig.Interactive = true
		request.RequestedConfig.Budget, request.BudgetNanos = budget.String(), int64(budget)
	})
	protocol, err := NewInteraction(*request, tasksession.SessionExpectation{}, td.RecordProviderIdentity)
	acpProjectRequire(t, err)
	run := &interactiveRun{t: t, td: td, result: make(chan outcome.Result, 1)}
	go func() {
		run.result <- execution.Run(td, permit, plan, execution.Options{Interaction: protocol, Lifetime: acpProjectWriterLifetime{}})
	}()
	return run
}

// await reads the saved state until it satisfies ready.
func (r *interactiveRun) await(what string, ready func(taskinteraction.InteractionState) bool) taskinteraction.InteractionState {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		state, err := r.td.InteractionState()
		if err != nil && !errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
			r.t.Fatal(err)
		}
		if err == nil && ready(state) {
			return state
		}
		select {
		case result := <-r.result:
			r.t.Fatalf("task ended before %s: %+v", what, result)
		default:
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("no %s; last state %+v (%v)", what, state, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *interactiveRun) question() taskinteraction.InteractionState {
	r.t.Helper()
	return r.await("question", func(state taskinteraction.InteractionState) bool { return len(state.PendingRequests) == 1 })
}

func (r *interactiveRun) submit(state taskinteraction.InteractionState, message taskinteraction.InteractionMessage) (string, error) {
	r.t.Helper()
	id, err := randomid.NewTaskID()
	acpProjectRequire(r.t, err)
	message.ID, message.TurnID = id, state.TurnID
	if message.Kind == "reply" {
		message.RequestID = state.PendingRequests[0].ID
	}
	_, err = r.td.SubmitInteraction(message)
	return id, err
}

func (r *interactiveRun) mustSubmit(state taskinteraction.InteractionState, message taskinteraction.InteractionMessage) string {
	r.t.Helper()
	id, err := r.submit(state, message)
	acpProjectRequire(r.t, err)
	return id
}

// finish returns the committed answer and the final interaction state.
func (r *interactiveRun) finish() (string, taskinteraction.InteractionState) {
	r.t.Helper()
	result := <-r.result
	acpProjectRequire(r.t, errors.Join(result.Error, result.CleanupError, result.ReceiptError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted {
		r.t.Fatalf("outcome %+v", result.Outcome)
	}
	payload, err := r.td.OpenPayload(result.Outcome)
	acpProjectRequire(r.t, err)
	answer, err := io.ReadAll(payload)
	acpProjectRequire(r.t, errors.Join(err, payload.Close()))
	state, err := r.td.InteractionState()
	acpProjectRequire(r.t, err)
	return string(answer), state
}

func acpAnswered(id int, result string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, id, result)
}

func acpPromptEnd(stop string) string {
	_, promptID := acpExchange{mode: opconfig.ModeReadOnly}.setup()
	return acpPromptResult(promptID, stop)
}

// One task answers, corrects, skips and withdraws questions and guides the turn
// through the real inbox. The agent checks the exact bytes it receives.
func TestInteractiveTaskThroughTheRealRunner(t *testing.T) {
	const note = `"note":{"type":"string","title":"Note"}`
	fields := strings.Join([]string{
		`"mode":{"type":"string","title":"Mode","oneOf":[{"const":"opt-7","title":"Fast"},{"const":"opt-9","title":"Safe"}]}`,
		`"fruit":{"type":"array","title":"Fruit","minItems":1,"maxItems":2,"items":{"enum":["Apple","Pear","Fig"]}}`, note,
	}, ",")
	required := strings.Replace(acpAsk(0, fields), `"required":[]`, `"required":["mode","fruit"]`, 1)
	end := acpPromptEnd("end_turn")
	run := startInteractiveRun(
		t, 20*time.Second,
		[]string{required},
		acpScriptStep{Await: acpAnswered(0, `{"action":"accept","content":{"fruit":["Pear","Apple"],"mode":"opt-9","note":"line 1\nline 2"}}`), Send: []string{acpAsk(1, `"q":{"type":"number"}`)}},
		acpScriptStep{Await: acpAnswered(1, `{"action":"decline"}`), Send: []string{strings.Replace(acpAsk(2, acpColor), `"form"`, `"url"`, 1)}},
		acpScriptStep{Await: `"id":2,"error":{"code":-32602,`, Send: []string{acpAsk(3, acpColor), acpWithdraw("3")}},
		acpScriptStep{Await: `"id":3,"error":{"code":-32800,`, Send: []string{acpAsk(4, acpColor+","+note)}},
		acpScriptStep{Await: acpAnswered(4, `{"action":"accept","content":{}}`), Send: []string{acpText(`"A"`, "first")}},
		acpScriptStep{Await: `"method":"_session/steering"`, Send: []string{`{"jsonrpc":"2.0",` + acpScriptID + `,` + acpInjected + `}`, acpText(`"B"`, "second"), end}},
	)
	state := run.question()
	valid := func() map[string][]string {
		return map[string][]string{"mode": {"opt-9"}, "fruit": {"Pear", "Apple"}, "note": {"line 1\nline 2"}}
	}
	for name, change := range map[string]func(map[string][]string){
		"label":            func(a map[string][]string) { a["mode"] = []string{"Safe"} },
		"unknown value":    func(a map[string][]string) { a["fruit"] = []string{"Kiwi"} },
		"repeated value":   func(a map[string][]string) { a["fruit"] = []string{"Pear", "Pear"} },
		"unknown question": func(a map[string][]string) { a["other"] = []string{"x"} },
		"too many":         func(a map[string][]string) { a["fruit"] = []string{"Pear", "Apple", "Fig"} },
		"missing":          func(a map[string][]string) { delete(a, "mode") },
	} {
		answers := valid()
		change(answers)
		if _, err := run.submit(state, taskinteraction.InteractionMessage{Kind: "reply", Answers: answers}); !errors.Is(err, taskinteraction.ErrInteractionRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
	first := state.PendingRequests[0].ID
	run.mustSubmit(state, taskinteraction.InteractionMessage{Kind: "reply", Answers: valid()})
	state = run.await("second question", func(state taskinteraction.InteractionState) bool {
		return len(state.PendingRequests) == 1 && state.PendingRequests[0].ID != first && len(state.PendingRequests[0].Questions) == 2
	})
	run.mustSubmit(state, taskinteraction.InteractionMessage{Kind: "reply"})
	state = run.await("answered question", func(state taskinteraction.InteractionState) bool { return len(state.PendingRequests) == 0 })
	guidance := run.mustSubmit(state, taskinteraction.InteractionMessage{Kind: "steer", Text: "/keep going"})
	answer, ended := run.finish()
	if want := answersOf("first", "second"); answer != want {
		t.Fatalf("answer %q, want %q", answer, want)
	}
	if !ended.Closed || len(ended.UnansweredRequests) != 0 || len(ended.Deliveries) != 3 {
		t.Fatalf("ended state %+v", ended)
	}
	for _, delivery := range ended.Deliveries {
		if delivery.State != "sent" {
			t.Fatalf("delivery %+v (guidance %s)", delivery, guidance)
		}
	}
}

// Declining ends OpenCode's turn. The answered question is not listed as
// unanswered even though the turn ends at once.
func TestDeclinedQuestionThroughTheRealRunner(t *testing.T) {
	for _, action := range []string{"decline", "cancel"} {
		run := startInteractiveRun(t, 20*time.Second, []string{acpAsk(0, acpColor)},
			acpScriptStep{Await: acpAnswered(0, `{"action":"`+action+`"}`), Send: []string{acpPromptEnd("cancelled")}})
		run.mustSubmit(run.question(), taskinteraction.InteractionMessage{Kind: "reply", Action: action})
		result := <-run.result
		state, err := run.td.InteractionState()
		acpProjectRequire(t, err)
		if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected || diagnosticCodes(result.Outcome.Diagnostics)[0] != "turn_ended_after_question" {
			t.Fatalf("%s: outcome %+v", action, result.Outcome)
		}
		if !state.Closed || len(state.UnansweredRequests) != 0 || state.Deliveries[0].State != "sent" {
			t.Fatalf("%s: ended state %+v", action, state)
		}
	}
}

func TestUnansweredQuestionIsListedWhenTheTurnEnds(t *testing.T) {
	run := startInteractiveRun(t, 20*time.Second, []string{acpAsk(0, acpColor), acpText(`"A"`, "done"), acpPromptEnd("end_turn")})
	answer, state := run.finish()
	if answer != "done" || !state.Closed || len(state.UnansweredRequests) != 1 {
		t.Fatalf("answer %q, ended state %+v", answer, state)
	}
}
