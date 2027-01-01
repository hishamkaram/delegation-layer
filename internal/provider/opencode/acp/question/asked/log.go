// Package asked remembers where OpenCode asked questions in one turn, to explain
// a turn that ended after one. It never keeps question text.
package asked

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/declined"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

const provider = "OpenCode"

// Log is bounded however many questions a turn asks. Its zero value is empty.
type Log struct {
	last        stdoutline.Location
	declined    declined.Log
	lastRefused bool
}

// Shown records a question that a person could answer.
func (l *Log) Shown(at stdoutline.Location) { l.last, l.lastRefused = at, false }

// Refused records a question that Delegate declined because it cannot show it.
func (l *Log) Refused(at stdoutline.Location) {
	l.declined.Add(at)
	l.last, l.lastRefused = at, true
}

// Last returns the location of the latest question, or the zero Location.
func (l *Log) Last() stdoutline.Location { return l.last }

// Diagnostics reports a question that Delegate declined.
func (l *Log) Diagnostics() []outputdiagnostic.OutputDiagnostic {
	return l.declined.Diagnostics(provider)
}

// Ending explains a turn that OpenCode cancelled after the latest question. It
// states the order of events, not that the question ended the turn.
func (l *Log) Ending() outputdiagnostic.OutputDiagnostic {
	if l.lastRefused {
		return l.declined.Diagnostic(provider, " OpenCode later ended the turn.")
	}
	return outputdiagnostic.OutputDiagnostic{
		Code: "turn_ended_after_question",
		Message: fmt.Sprintf("OpenCode asked a question and later ended the turn. The question is on line %d of the task's raw stdout. "+
			"Declining or cancelling an OpenCode question ends its turn; an answer without optional questions lets it continue.", l.last.Line),
		Event:  l.last.Line,
		Offset: l.last.Offset,
	}
}
