package acp

import (
	"fmt"
	"io"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/guided"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/question"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

// evaluateGuided is the acp-interactive-v1 interpretation. A turn in which
// guidance added no answer is judged exactly as acp-v2 judges it. Otherwise the
// second replay measures each kept message and the third streams them.
func evaluateGuided(replay acpReplay, out io.Writer) (taskinterpretation.Interpretation, error) {
	survey := &acpMessageRuns{turn: &guided.Turn{}}
	session, err := replay.run(nil, survey, &question.Observer{})
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if rejected, refused := rejectTurn(replay.input, session, survey); refused {
		return rejected, nil
	}
	kept, notes := survey.turn.Answers(), unclearDiagnostics(survey.turn.Unclear())
	if survey.facts.unavailable || len(kept) < 2 {
		return commitFinalRun(replay, out, session, survey, notes...)
	}
	measured := &acpMessageRuns{turn: &guided.Turn{}, parts: guided.Measure(kept)}
	if err = replayGuided(replay, nil, session, measured, survey); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if measured.parts.Repeated() {
		return commitWholeTurn(replay, out, session, survey)
	}
	parts := measured.parts.Nonblank()
	if len(parts) == 0 {
		return acpRejection(outputcheck.Empty, session, acpDiagnostic(outputcheck.Empty), notes...), nil
	}
	writer := guided.NewWriter(out, parts)
	streamed := &acpMessageRuns{turn: &guided.Turn{}, writer: writer, target: &acpRunTarget{scope: acpScopeGuided}}
	if err = replayGuided(replay, writer, session, streamed, survey); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if err = writer.Finish(); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return acpCommitted(session, append(notes, progressDiagnostics(parts)...)...), nil
}

// commitWholeTurn streams all root text of a guided turn whose message
// boundaries are ambiguous.
func commitWholeTurn(replay acpReplay, out io.Writer, session *acpSession, survey *acpMessageRuns) (taskinterpretation.Interpretation, error) {
	scope, diagnostics := acpSelectAnswer(survey.facts, true)
	if !session.answer.nonblank {
		return acpRejection(outputcheck.Empty, session, acpDiagnostic(outputcheck.Empty), diagnostics...), nil
	}
	streamed := &acpMessageRuns{turn: &guided.Turn{}, target: &acpRunTarget{scope: scope}}
	if err := replayGuided(replay, out, session, streamed, survey); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return acpCommitted(session, diagnostics...), nil
}

// replayGuided replays the evidence again and also requires the same kept
// messages as the first replay.
func replayGuided(replay acpReplay, sink io.Writer, first *acpSession, runs, survey *acpMessageRuns) error {
	if err := replayFinalRun(replay, sink, first, runs, survey.facts); err != nil {
		return err
	}
	if !slices.Equal(runs.turn.Answers(), survey.turn.Answers()) || runs.turn.Unclear() != survey.turn.Unclear() {
		return unstableReplay()
	}
	return nil
}

func unclearDiagnostics(unclear guided.Unclear) []outputdiagnostic.OutputDiagnostic {
	if unclear.Count == 0 {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code: "guided_message_left_out",
		Message: fmt.Sprintf("OpenCode may have finished %d earlier answer(s) before it read guidance, but a tool call followed, so the text may only report progress and is not in the result. "+
			"The first one starts on line %d of the task's raw stdout.", unclear.Count, unclear.First.Line),
		Event:  unclear.First.Line,
		Offset: unclear.First.Offset,
	}}
}

func progressDiagnostics(parts []guided.Part) []outputdiagnostic.OutputDiagnostic {
	index := slices.IndexFunc(parts, func(part guided.Part) bool { return part.Tool })
	if index < 0 {
		return nil
	}
	first := parts[index].At
	return []outputdiagnostic.OutputDiagnostic{{
		Code: "guided_message_may_be_progress",
		Message: fmt.Sprintf("OpenCode was writing a message when it took guidance, and a tool call followed. The result keeps that text, which may report progress instead of an answer. "+
			"The first such message starts on line %d of the task's raw stdout.", first.Line),
		Event:  first.Line,
		Offset: first.Offset,
	}}
}
