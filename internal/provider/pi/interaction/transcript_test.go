package interaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// The lines below follow the records that Pi documents for its RPC mode.
const (
	otherSession = "123e4567-e89b-12d3-a456-426614174001"

	agentStart = `{"type":"agent_start"}`
	settled    = `{"type":"agent_settled","aborted":false}`
	aborted    = `{"type":"agent_settled","aborted":true}`
	started    = `{"id":"delegate-brief","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`

	compactionStart = `{"type":"compaction_start","reason":"threshold"}`
	compactionEnd   = `{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false}`
)

func stateAnswer(id, session string, streaming, compacting bool) string {
	return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"sessionId":%q,"isStreaming":%t,"isCompacting":%t,"messageCount":2}}`, id, session, streaming, compacting)
}

var (
	bound = stateAnswer("delegate-session", pifixture.UUID, false, false)
	idle  = idleAfter(0)
	busy  = stateAnswer("delegate-state-0", pifixture.UUID, true, false)
)

// idleAfter answers the idle check that follows that many replies to questions.
func idleAfter(questions int) string {
	return stateAnswer(fmt.Sprintf("delegate-state-%d", questions), pifixture.UUID, false, false)
}

func userMessage(text string) []string {
	message := fmt.Sprintf(`{"role":"user","content":[{"type":"text","text":%q}]}`, text)
	return []string{`{"type":"message_start","message":` + message + `}`, `{"type":"message_end","message":` + message + `}`}
}

// turn holds one model turn. extra fields join its message.
func turn(text, stop, extra string, before ...string) []string {
	message := fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":%q%s}`, text, stop, extra)
	lines := append([]string{`{"type":"turn_start"}`}, before...)
	return append(
		lines,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_end","message":`+message+`}`,
		`{"type":"turn_end","message":`+message+`,"toolResults":[]}`,
	)
}

// run holds one complete agent run, whose last turn agent_end repeats.
func run(turns ...[]string) []string {
	lines := []string{agentStart}
	last := ""
	for _, one := range turns {
		lines = append(lines, one...)
		for _, line := range one {
			if message, found := strings.CutPrefix(line, `{"type":"turn_end","message":`); found {
				last = strings.TrimSuffix(message, `,"toolResults":[]}`)
			}
		}
	}
	return append(lines, `{"type":"agent_end","messages":[`+last+`]}`)
}

// answered holds a run that gave one answer.
func answered(text string) []string { return run(turn(text, "stop", "", userMessage("brief")...)) }

func queue(messages ...string) string {
	list, err := json.Marshal(append([]string{}, messages...))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"type":"queue_update","steering":%s,"followUp":[]}`, list)
}

func steerAnswer(message, disposition string) string {
	return fmt.Sprintf(`{"id":"delegate-steer-%s","type":"response","command":"steer","success":true,"data":{"disposition":%q}}`, message, disposition)
}

// session drives the live protocol and keeps what Pi printed.
type session struct {
	t        *testing.T
	protocol exectransport.InteractionProtocol
	printed  []string
	sent     []map[string]any
	ready    int
	fates    map[string]taskinteraction.InteractionDelivery
	recorded []tasksession.SessionIdentity
	progress []exectransport.Progress
	done     bool
	fault    error
}

func newSession(t *testing.T, expected tasksession.SessionExpectation) *session {
	t.Helper()
	s := &session{t: t, fates: map[string]taskinteraction.InteractionDelivery{}}
	protocol, err := NewProtocol(pifixture.Request(picontract.ModeReadOnly), expected, func(identity tasksession.SessionIdentity) error {
		s.recorded = append(s.recorded, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.protocol = protocol
	frames, err := protocol.Start([]byte("the brief"))
	if err != nil {
		t.Fatal(err)
	}
	s.keep(frames)
	return s
}

// newRunningSession starts a session whose brief Pi has begun to work on.
func newRunningSession(t *testing.T) *session {
	t.Helper()
	s := newSession(t, tasksession.SessionExpectation{})
	s.print(bound, started, agentStart)
	if s.fault != nil || s.ready != 1 {
		t.Fatalf("ready=%d fault=%v", s.ready, s.fault)
	}
	return s
}

func (s *session) keep(frames [][]byte) {
	s.t.Helper()
	for _, frame := range frames {
		var sent map[string]any
		if err := json.Unmarshal(frame, &sent); err != nil {
			s.t.Fatalf("frame %q: %v", frame, err)
		}
		s.sent = append(s.sent, sent)
	}
}

func (s *session) follow(progress exectransport.Progress) {
	if progress != exectransport.ProgressUnchanged {
		s.progress = append(s.progress, progress)
	}
}

// print passes Pi's lines to the protocol, and after a refusal only watches how
// Pi closes, as the runner does.
func (s *session) print(lines ...string) {
	s.t.Helper()
	for _, line := range lines {
		s.printed = append(s.printed, line)
		if s.fault != nil || s.done {
			observer, ok := s.protocol.(exectransport.ClosingObserver)
			if !ok {
				s.t.Fatal("the protocol does not watch how Pi closes")
			}
			data := []byte(line)
			s.follow(observer.ObserveClosing(providerjson.Value{Reader: bytes.NewReader(data), End: int64(len(data))}))
			continue
		}
		update, err := s.protocol.Receive([]byte(line))
		if err != nil {
			s.fault = err
			continue
		}
		if update.Done && len(update.Outbound) > 0 {
			s.t.Fatal("the end of the run still sent a command")
		}
		s.keep(update.Outbound)
		s.done = s.done || update.Done
		s.follow(update.Progress)
		for _, event := range update.Events {
			switch event.Kind {
			case "ready":
				s.ready++
			case "delivery":
				s.fates[event.Delivery.MessageID] = *event.Delivery
			default:
				s.t.Fatalf("unexpected event %+v", event)
			}
		}
	}
}

func (s *session) steer(id, text string) error {
	frame, err := s.protocol.Encode(taskinteraction.InteractionMessage{ID: id, Kind: "steer", TurnID: pifixture.TaskID, Text: text})
	if err == nil {
		s.keep([][]byte{frame})
	}
	return err
}

func (s *session) requireSteer(id, text string) {
	s.t.Helper()
	if err := s.steer(id, text); err != nil {
		s.t.Fatal(err)
	}
}

// last returns the newest command that Delegate sent.
func (s *session) last() map[string]any { return s.sent[len(s.sent)-1] }

func (s *session) requireFate(id, state, reason string) {
	s.t.Helper()
	if fate := s.fates[id]; fate.State != state || fate.Reason != reason {
		s.t.Fatalf("message %s: %+v, want %q %q", id[:1], fate, state, reason)
	}
}

// judge reads the printed lines again as sealed evidence. The live run and the
// replay must agree on whether the run ended.
func (s *session) judge() pievidence.Result {
	s.t.Helper()
	result := judge(s.t, tasksession.SessionExpectation{}, s.printed...)
	committed := result.Interpretation.Refusal == ""
	if live := s.fault == nil && s.protocol.Complete() == nil; committed && !live {
		s.t.Fatalf("the replay committed a run that did not end live: fault=%v", s.fault)
	}
	return result
}

func judge(t *testing.T, expected tasksession.SessionExpectation, lines ...string) pievidence.Result {
	t.Helper()
	return judgeExit(t, 0, expected, lines...)
}

func judgeExit(t *testing.T, exitCode int, expected tasksession.SessionExpectation, lines ...string) pievidence.Result {
	t.Helper()
	stdout := []byte(strings.Join(lines, "\n") + "\n")
	interpreter := NewInterpreter(picontract.ModeReadOnly)
	seal := pievidence.Seal(interpreter.Reference(), stdout, nil)
	seal.ExitCode = exitCode
	var answer bytes.Buffer
	interpretation, err := interpreter.Evaluate(
		predicate.Input{Seal: seal, ExpectedSession: expected}, pievidence.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil {
		t.Fatal(err)
	}
	return pievidence.Result{Interpretation: interpretation, Answer: answer.String()}
}

func requireDiagnostics(t *testing.T, result pievidence.Result, codes ...string) {
	t.Helper()
	var got []string
	for _, diagnostic := range result.Interpretation.Diagnostics {
		got = append(got, diagnostic.Code)
	}
	if strings.Join(got, " ") != strings.Join(codes, " ") {
		t.Fatalf("diagnostics=%v, want %v", got, codes)
	}
}

func requireFault(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("fault=%v, want %v", got, want)
	}
}

func join(groups ...[]string) []string {
	var lines []string
	for _, group := range groups {
		lines = append(lines, group...)
	}
	return lines
}

func one(lines ...string) []string { return lines }
