package acp

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/guided"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/messageid"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/question"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/stdoutline"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

// acpAnswerScope names the root text a replay streams to its sink.
type acpAnswerScope int

const (
	// acpScopeNone streams nothing; the facts-only replays use it.
	acpScopeNone acpAnswerScope = iota
	// acpScopeFinalRun streams the text of the final run only.
	acpScopeFinalRun
	// acpScopeWholeTurn streams every root text chunk of the prompt.
	acpScopeWholeTurn
	// acpScopeGuided streams to a guided writer, which picks its messages.
	acpScopeGuided
)

// acpRunFacts are the decision-relevant run facts one replay derives from the
// root message chunks of the prompt. Runs counts maximal sequences of root
// chunks naming one messageId; last is the identity of the final run and
// lastNonblank whether that run had nonwhitespace text.
type acpRunFacts struct {
	runs         int64
	last         messageid.ID
	lastNonblank bool
	unavailable  bool
	malformed    bool
}

// acpRunTarget carries the first replay's final run into later replays.
type acpRunTarget struct {
	runs  int64
	final messageid.ID
	scope acpAnswerScope
}

// acpMessageRuns observes root message runs for one replay. It retains only
// fixed-size facts. repeated is known only once a target names the final
// run: the final messageId also named an earlier run. err is an operational
// evidence read failure, never a property of the native stream.
type acpMessageRuns struct {
	target   *acpRunTarget
	facts    acpRunFacts
	repeated bool
	err      error
	// turn, parts and writer follow the messages of a guided turn. Only the
	// interactive contract attaches them.
	turn   *guided.Turn
	parts  *guided.Parts
	writer *guided.Writer
}

// message observes one root agent_message_chunk. Its messageId is decoded
// only here, so selector metadata never becomes a reducer fault: the live
// protocol and acp-v1 never read it.
func (r *acpMessageRuns) message(update providerjson.Value, at stdoutline.Location) {
	id, state, err := messageid.Decode(update)
	if err != nil {
		if r.err == nil {
			r.err = err
		}
		return
	}
	switch state {
	case messageid.Absent:
		r.facts.unavailable = true
	case messageid.Malformed:
		r.facts.malformed = true
	case messageid.Present:
		r.observe(id)
		r.turn.Message(r.facts.runs, id, at)
	}
}

// observe extends the current run or starts the next one.
func (r *acpMessageRuns) observe(id messageid.ID) {
	if r.facts.runs > 0 && id == r.facts.last {
		return
	}
	r.facts.runs++
	r.facts.last, r.facts.lastNonblank = id, false
	if r.target != nil && r.facts.runs < r.target.runs && id == r.target.final {
		r.repeated = true
	}
	r.parts.Start(r.facts.runs, id)
	r.writer.Start(r.facts.runs)
}

// text records decoded root text of the current run.
func (r *acpMessageRuns) text(p []byte) {
	if !r.facts.lastNonblank && len(bytes.TrimSpace(p)) > 0 {
		r.facts.lastNonblank = true
	}
	r.parts.Text(p)
}

// streams reports whether the current root text belongs to the selected
// answer.
func (r *acpMessageRuns) streams() bool {
	if r.target == nil {
		return false
	}
	switch r.target.scope {
	case acpScopeNone:
		return false
	case acpScopeFinalRun:
		return r.facts.runs == r.target.runs
	case acpScopeWholeTurn, acpScopeGuided:
		return true
	default:
		return false
	}
}

// readFault returns the operational read failure of an optional observer.
func (r *acpMessageRuns) readFault() error {
	if r == nil {
		return nil
	}
	return errors.Join(r.err, r.turn.Fault())
}

// evaluateFinalRun is the acp-v2 interpretation, through three bounded
// replays of the canonical reducer. The first validates the turn and finds
// the final run; the second learns whether the final messageId also named an
// earlier run; the third streams the selected answer. Each later replay must
// reproduce the facts of the earlier ones.
func evaluateFinalRun(replay acpReplay, out io.Writer) (taskinterpretation.Interpretation, error) {
	survey := &acpMessageRuns{}
	session, err := replay.run(nil, survey, &question.Observer{})
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if rejected, refused := rejectTurn(replay.input, session, survey); refused {
		return rejected, nil
	}
	return commitFinalRun(replay, out, session, survey)
}

// rejectTurn refuses a turn that failed or whose messages cannot be told apart.
func rejectTurn(input predicate.Input, session *acpSession, survey *acpMessageRuns) (taskinterpretation.Interpretation, bool) {
	if refusal := acpTurnRefusal(input, session); refusal != "" {
		return acpRejection(refusal, session, acpTurnDiagnostic(refusal, input.Seal, session)), true
	}
	if survey.facts.malformed {
		return acpRejection(outputcheck.Malformed, session, acpDiagnostic(outputcheck.Malformed)), true
	}
	return taskinterpretation.Interpretation{}, false
}

// commitFinalRun makes the second and third replay of a turn that session
// completed. notes explain what a guided turn left out of the answer.
func commitFinalRun(replay acpReplay, out io.Writer, session *acpSession, survey *acpMessageRuns, notes ...outputdiagnostic.OutputDiagnostic) (taskinterpretation.Interpretation, error) {
	target := acpRunTarget{runs: survey.facts.runs, final: survey.facts.last, scope: acpScopeNone}
	check := &acpMessageRuns{target: &target}
	if err := replayFinalRun(replay, nil, session, check, survey.facts); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	scope, diagnostics := acpSelectAnswer(check.facts, check.repeated)
	if scope == acpScopeFinalRun {
		diagnostics = notes
	}
	nonblank := check.facts.lastNonblank
	if scope == acpScopeWholeTurn {
		nonblank = session.answer.nonblank
	}
	if !nonblank {
		return acpRejection(outputcheck.Empty, session, acpDiagnostic(outputcheck.Empty), diagnostics...), nil
	}
	target.scope = scope
	streamed := &acpMessageRuns{target: &target}
	if err := replayFinalRun(replay, out, session, streamed, check.facts); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if streamed.repeated != check.repeated {
		return taskinterpretation.Interpretation{}, unstableReplay()
	}
	return acpCommitted(session, diagnostics...), nil
}

// replayFinalRun replays the evidence again and requires the same completed
// session, whole-turn answer facts, run facts, and first unshown question as
// the first replay.
func replayFinalRun(replay acpReplay, sink io.Writer, first *acpSession, runs *acpMessageRuns, want acpRunFacts) error {
	replayed, err := replay.run(sink, runs, &question.Observer{})
	if err != nil {
		return err
	}
	if replayed.completion() != nil || replayed.session != first.session || replayed.answer.seen != first.answer.seen ||
		replayed.answer.nonblank != first.answer.nonblank || runs.facts != want || replayed.questions.First() != first.questions.First() {
		return unstableReplay()
	}
	return nil
}

func unstableReplay() error {
	return fmt.Errorf("%w: OpenCode ACP replay was not deterministic", task.ErrEvidenceFault)
}

// acpSelectAnswer selects the final run unless the message boundaries are
// unavailable or ambiguous; then every root text chunk is the answer and a
// diagnostic reports why.
func acpSelectAnswer(facts acpRunFacts, repeated bool) (acpAnswerScope, []outputdiagnostic.OutputDiagnostic) {
	switch {
	case facts.unavailable:
		return acpScopeWholeTurn, []outputdiagnostic.OutputDiagnostic{{
			Code:    "answer_message_boundary_unavailable",
			Message: "OpenCode did not identify every root answer message; the answer is all root text of the prompt.",
			Field:   "messageId",
		}}
	case repeated:
		return acpScopeWholeTurn, []outputdiagnostic.OutputDiagnostic{{
			Code:    "answer_message_boundary_ambiguous",
			Message: "OpenCode's final answer message also appeared earlier in the prompt; the answer is all root text of the prompt.",
			Field:   "messageId",
		}}
	default:
		return acpScopeFinalRun, nil
	}
}
