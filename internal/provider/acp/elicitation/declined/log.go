// Package declined remembers that Delegate declined a question it cannot show,
// so that the result can say so. It never keeps question text.
package declined

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// Log keeps the first such question of a turn. Its zero value is empty.
type Log struct{ first stdoutline.Location }

// Add records a declined question.
func (l *Log) Add(at stdoutline.Location) {
	if l.first == (stdoutline.Location{}) {
		l.first = at
	}
}

// Diagnostics reports the declined question of the named provider, if any.
func (l *Log) Diagnostics(provider string) []outputdiagnostic.OutputDiagnostic {
	if l.first == (stdoutline.Location{}) {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{l.Diagnostic(provider, "")}
}

// Diagnostic reports the declined question. ending says what followed it.
func (l *Log) Diagnostic(provider, ending string) outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{
		Code: "question_declined",
		Message: fmt.Sprintf("%s asked a question in a form that Delegate cannot show, so Delegate declined it.%s "+
			"The first one is on line %d of the task's raw stdout. Read that record and, if the answer matters, give it in a continuation or a new brief.", provider, ending, l.first.Line),
		Event:  l.first.Line,
		Offset: l.first.Offset,
	}
}
