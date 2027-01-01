package acp

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const taskID = "0123456789abcdef0123456789abcdef"

// step is one moment of a conversation: a line that agy printed, guidance that
// the requester sent, or their reply to the open question. The files under
// testdata/recorded hold real runs of agy 1.6.7, without private values, with
// long texts shortened and updates that carry no result left out.
type step struct {
	Agy   json.RawMessage `json:"agy,omitempty"`
	Steer string          `json:"steer,omitempty"`
	Reply *struct {
		Action  string              `json:"action"`
		Answers map[string][]string `json:"answers"`
	} `json:"reply,omitempty"`
}

func recorded(t *testing.T, name string) []step {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "recorded", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var steps []step
	for line := range strings.Lines(string(data)) {
		var one step
		if err = json.Unmarshal([]byte(line), &one); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, one)
	}
	return steps
}

func agy(lines ...string) []step {
	steps := make([]step, len(lines))
	for index, line := range lines {
		steps[index] = step{Agy: json.RawMessage(line)}
	}
	return steps
}

// conversation is what the live protocol did with a list of steps.
type conversation struct {
	sent     []string
	recorded []string
	events   []taskinteraction.InteractionEvent
	// done is the step after which the task ended, or -1.
	done  int
	fault error
	// refused holds the messages that Encode did not take.
	refused  []error
	complete error
	// before holds how many frames were sent when agy recorded the session.
	before int
	stdout []byte
}

type launch struct {
	config   taskrequest.TaskConfig
	expected tasksession.SessionExpectation
}

func ordinary(permission string) launch {
	return launch{config: taskrequest.TaskConfig{Interactive: true, Permission: permission}}
}

func resumed(permission string) launch {
	one := ordinary(permission)
	one.expected = tasksession.SessionExpectation{Required: true, ID: agyfixture.Conversation}
	return one
}

func (k launch) protocol(t *testing.T, c *conversation) exectransport.InteractionProtocol {
	t.Helper()
	request := taskspec.TaskRecord{TaskID: taskID, Provider: agycontract.Provider, Mode: k.config.Permission, CanonicalCwd: "/work", RequestedConfig: k.config}
	if k.expected.Required {
		request.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: k.expected.ID}
	}
	live, err := NewProtocol(request, k.expected, func(identity tasksession.SessionIdentity) error {
		c.recorded, c.before = append(c.recorded, identity.ConversationID), len(c.sent)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return live
}

// play runs the steps through the live protocol as the runner does.
func (k launch) play(t *testing.T, steps []step) conversation {
	t.Helper()
	c := conversation{done: -1}
	live := k.protocol(t, &c)
	frames, err := live.Start([]byte("the brief"))
	if err != nil {
		t.Fatal(err)
	}
	c.send(frames)
	question := ""
	for index, one := range steps {
		if one.Agy == nil {
			c.user(t, live, one, question)
			continue
		}
		update := c.printed(live, one.Agy)
		for _, event := range update.Events {
			if event.Kind == "request" {
				question = event.Request.ID
			}
		}
		if update.Done {
			if c.done >= 0 {
				t.Fatal("the task ended twice")
			}
			c.done = index
		}
	}
	c.complete = live.Complete()
	return c
}

// user sends guidance, or a reply to the open question.
func (c *conversation) user(t *testing.T, live exectransport.InteractionProtocol, one step, question string) {
	t.Helper()
	message := taskinteraction.InteractionMessage{ID: one.Steer, TurnID: taskID, Kind: "steer", Text: "the guidance"}
	if one.Reply != nil {
		message = taskinteraction.InteractionMessage{ID: strings.Repeat("e", 32), TurnID: taskID, Kind: "reply", RequestID: question, Action: one.Reply.Action, Answers: one.Reply.Answers}
	}
	frame, err := live.Encode(message)
	if err != nil {
		c.refused = append(c.refused, err)
		return
	}
	c.send([][]byte{frame})
	observer, ok := live.(exectransport.WrittenObserver)
	if !ok {
		t.Fatal("the protocol does not observe written messages")
	}
	c.events = append(c.events, observer.Written(message.ID)...)
}

// printed hands over one line of agy until the protocol fails, as the runner does.
func (c *conversation) printed(live exectransport.InteractionProtocol, line []byte) exectransport.InteractionUpdate {
	c.stdout = append(append(c.stdout, line...), '\n')
	if c.fault != nil {
		return exectransport.InteractionUpdate{}
	}
	update, err := live.Receive(line)
	if err != nil {
		c.fault = err
		return exectransport.InteractionUpdate{}
	}
	c.send(update.Outbound)
	c.events = append(c.events, update.Events...)
	return update
}

func (c *conversation) send(frames [][]byte) {
	for _, frame := range frames {
		c.sent = append(c.sent, string(frame))
	}
}

// delivery returns the last state of a guidance message.
func (c *conversation) delivery(id string) string {
	state := ""
	for _, event := range c.events {
		if event.Delivery != nil && event.Delivery.MessageID == id {
			state = event.Delivery.State
		}
	}
	return state
}

func (c *conversation) sentWith(part string) bool {
	return slices.ContainsFunc(c.sent, func(frame string) bool { return strings.Contains(frame, part) })
}

type evidence []byte

func (e evidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	if stream == predicate.Stdout {
		return consume(bytes.NewReader(e))
	}
	return consume(strings.NewReader(""))
}

type result struct {
	taskinterpretation.Interpretation
	answer string
}

// interpret reads the output again, sealed the way the runner seals it.
func (k launch) interpret(t *testing.T, c conversation, edit ...func(*predicate.Input)) result {
	t.Helper()
	interpreter := NewInterpreter(k.config.Permission)
	input := predicate.Input{Seal: agyfixture.Seal(interpreter.Reference(), c.stdout), RequestedConfig: k.config, ExpectedSession: k.expected}
	if err := c.fault; err != nil {
		input.Seal.Error = exectransport.InteractionFault(err)
	} else if c.complete != nil {
		input.Seal.Error = exectransport.InteractionFault(c.complete)
	}
	for _, change := range edit {
		change(&input)
	}
	var out bytes.Buffer
	interpretation, err := interpreter.Evaluate(input, evidence(c.stdout), &out)
	if err != nil {
		t.Fatal(err)
	}
	if interpretation.Verdict == task.VerdictRejected && out.Len() != 0 {
		t.Fatalf("a rejected result published %q", out.String())
	}
	return result{interpretation, out.String()}
}

func (r result) requireAnswer(t *testing.T, want string) {
	t.Helper()
	if r.Verdict != task.VerdictCommitted || r.answer != want || r.Session == nil || r.Session.ConversationID != agyfixture.Conversation {
		t.Fatalf("result = %+v, answer %q, want %q", r.Interpretation, r.answer, want)
	}
}

func (r result) requireRefusal(t *testing.T, want, code string) {
	t.Helper()
	if r.Verdict != task.VerdictRejected || r.Refusal != want || r.Session != nil || len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != code {
		t.Fatalf("result = %+v, want %q with %q", r.Interpretation, want, code)
	}
}
