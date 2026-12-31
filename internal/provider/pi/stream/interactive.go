package stream

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/pi/answer"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

const userRole = "user"

// interactiveState is what the turn rules keep only for an interactive run,
// where every completed turn is an answer. JSON mode has one answer and passes
// a nil receiver.
type interactiveState struct {
	briefSeen bool
	guided    bool
	answers   []interactiveAnswer
}

// interactiveAnswer locates one answer in the sealed output.
type interactiveAnswer struct {
	origin     answers.Origin
	start, end int64
	size       int64
}

func (s *interactiveState) observeMessage(role string) {
	if s == nil || role != userRole {
		return
	}
	s.guided = s.briefSeen
	s.briefSeen = true
}

func (s *interactiveState) observeTurn(message providerjson.Value, decoded piCurrentMessage) {
	if s == nil || decoded.stopReason != "stop" || decoded.errorMessage != "" || !decoded.text.Nonblank() {
		return
	}
	origin := answers.Caller
	if s.guided {
		origin = answers.Guidance
	}
	s.answers = append(s.answers, interactiveAnswer{origin: origin, start: message.Start, end: message.End, size: decoded.text.Len()})
}

// Turns applies the ordinary turn rules to an interactive run, which differs in
// four ways: the session comes from Bind instead of a header, settlement can be
// followed by another cycle, extension messages may stand between turns, and
// every completed turn is an answer.
type Turns struct{ state eventState }

// NewTurns returns the rules of one interactive run.
func NewTurns() *Turns {
	return &Turns{state: eventState{
		current: true, allowNativeRetry: true, rejectTrailingRetryEnd: true, requireAgentEndErrorMatch: true,
		nativeOutcome: true, extensionMessages: true, interactive: &interactiveState{},
	}}
}

// Bind names the session that the run belongs to.
func (t *Turns) Bind(sessionID string) {
	t.state.sessionID, t.state.sessionSeen = sessionID, true
}

// Observe applies one event in stream order. After an error the run is invalid
// and later events change nothing.
func (t *Turns) Observe(event pievent.Record) error {
	applyPiCurrentEvent(&t.state, event)
	return t.state.semanticErr
}

// Reject makes the run invalid for a reason outside the turn rules.
func (t *Turns) Reject(reason error) { t.state.markSemantic(reason.Error()) }

// Settled reports whether Pi settled and no cycle or extension message has
// started since.
func (t *Turns) Settled() bool { return t.state.agentSettled && !t.state.extensionMessageOpen }

// Interpret judges the run and writes its answers. over tells whether the run
// ended, which only the protocol's owner knows. raw must be the evidence whose
// events were observed.
func (t *Turns) Interpret(input predicate.Input, raw predicate.Evidence, over bool, out io.Writer) (taskinterpretation.Interpretation, error) {
	refusal := refusalFor(input, t.state)
	if refusal == "" && !over {
		refusal = refusalIncomplete
	}
	if refusal != "" {
		return rejected(t.state, refusal), nil
	}
	if err := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		return writeInteractiveAnswers(reader, t.state.interactive.answers, out)
	}); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return committed(t.state), nil
}

// writeInteractiveAnswers publishes one answer byte-exact and several as
// sections, in stream order.
func writeInteractiveAnswers(reader io.Reader, list []interactiveAnswer, out io.Writer) error {
	switch len(list) {
	case 0:
		return errors.New("a completed Pi run has no answer")
	case 1:
		return answertext.CopyMessage(reader, list[0].start, list[0].end, out)
	}
	sections, err := answers.Begin(out)
	if err != nil {
		return err
	}
	next := 0
	semanticErr, readErr := providerjson.ReadRecords(reader, func(record providerjson.Value, _ uint64) error {
		if next == len(list) || list[next].start < record.Start || list[next].end > record.End {
			return nil
		}
		answer := list[next]
		index := int64(next)
		next++
		return sections.Append(index, answer.origin, answer.size, func(body io.Writer) error {
			return answertext.CopyRecordMessage(record, answer.start, answer.end, body)
		})
	})
	if err = errors.Join(semanticErr, readErr); err != nil {
		return err
	}
	if next != len(list) {
		return errors.New("a Pi answer was not found in the evidence")
	}
	return nil
}
