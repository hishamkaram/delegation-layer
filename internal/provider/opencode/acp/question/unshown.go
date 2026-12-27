// Package question recognizes OpenCode's own report that a question the model
// asked could not be shown to anyone.
package question

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

const (
	statusFailed = "failed"
	// unshownText is the fixed error OpenCode gives a question tool call when
	// the client cannot show the question. OpenCode 2.0.28 through 2.6.7 send
	// it unchanged. Questions denied by a permission rule, abandoned by a
	// cancelled turn or rejected for invalid input fail with other text.
	unshownText = "The question couldn't be shown to the user in this client. Continue without an answer: make reasonable assumptions and state them, or ask the user in your reply if you can't proceed."
)

// Location is one stdout record: its one-based line and the zero-based byte
// offset of its first byte. The zero value names no record.
type Location struct {
	Line   uint64
	Offset int64
}

// Observer keeps the location of the first report in one turn and never any
// provider text, so its state is bounded however many questions a turn asks.
// A nil Observer observes nothing and reports nothing.
type Observer struct {
	first Location
	err   error
}

// Observe checks one tool_call_update. An update whose fields are missing or
// unusable is not a report, because tool calls never decide a turn. A failure
// to read the evidence is kept for Fault.
func (o *Observer) Observe(update providerjson.Value, at Location) {
	if o == nil || o.err != nil || o.first != (Location{}) {
		return
	}
	unshown, err := reportsUnshown(update)
	var field *fieldfault.FieldError
	switch {
	case errors.As(err, &field):
	case err != nil:
		o.err = fmt.Errorf("reading OpenCode ACP tool call update: %w", err)
	case unshown:
		o.first = at
	}
}

func reportsUnshown(update providerjson.Value) (bool, error) {
	fields, err := update.Object("status", "rawOutput")
	if err != nil {
		return false, err
	}
	if failed, matchErr := equals(fields, "status", statusFailed); matchErr != nil || !failed {
		return false, matchErr
	}
	output, ok := fields["rawOutput"]
	if !ok {
		return false, nil
	}
	fields, err = output.Object("error")
	if err != nil {
		return false, err
	}
	return equals(fields, "error", unshownText)
}

// equals compares the decoded string member name with want. Longer text is a
// field fault as soon as it exceeds want, so it is never retained.
func equals(fields map[string]providerjson.Value, name, want string) (bool, error) {
	value, ok := fields[name]
	if !ok {
		return false, nil
	}
	text, err := value.String(len(want))
	return err == nil && text == want, err
}

// First returns the location of the first report, or the zero Location.
func (o *Observer) First() Location {
	if o == nil {
		return Location{}
	}
	return o.first
}

// Fault returns the evidence read failure that interrupted observation. It is
// operational, never a property of the native stream.
func (o *Observer) Fault() error {
	if o == nil {
		return nil
	}
	return o.err
}

// Diagnostics tells the caller that a question went unanswered and where the
// record is. It copies no provider text, since a question can be private.
func (o *Observer) Diagnostics() []outputdiagnostic.OutputDiagnostic {
	first := o.First()
	if first == (Location{}) {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code: "question_unshown",
		Message: fmt.Sprintf("OpenCode reported that a question could not be shown, so no answer was supplied. "+
			"The first report is on line %d of the task's raw stdout. Read that record for the question and, if the answer matters, give it in a continuation or a new brief.", first.Line),
		Event:  first.Line,
		Offset: first.Offset,
	}}
}
