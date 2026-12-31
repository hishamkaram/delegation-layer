// Package display is the common form of what a provider prints while it works.
// It is shown to people and never decides a task's result.
package display

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

const (
	// MaxTextBytes bounds the text of one Text and one ToolOutput.
	MaxTextBytes = 64 << 10
	// MaxSummaryBytes bounds a tool's one-line description.
	MaxSummaryBytes = 4 << 10
	// MaxNameBytes bounds provider-chosen names and item IDs.
	MaxNameBytes = 512
)

// Kind says which field of an Output is set. Its values are public.
type Kind string

const (
	KindText       Kind = "text"
	KindTool       Kind = "tool"
	KindNotice     Kind = "notice"
	KindUnknown    Kind = "unknown"
	KindUnreadable Kind = "unreadable"
)

// Mode says what a Text does to the text already shown for its item.
type Mode string

const (
	// Append adds a piece as the provider writes it.
	Append Mode = "append"
	// Replace starts the item again with its finished text.
	Replace Mode = "replace"
)

// Text is one part of what the agent wrote. A text longer than MaxTextBytes
// has several parts, all with the same mode; More is false on the last one.
// With Replace, part 1 discards what the item showed and later parts extend it.
type Text struct {
	Item string `json:"item"`
	Mode Mode   `json:"mode"`
	Part int    `json:"part"`
	More bool   `json:"more"`
	Text string `json:"text"`
}

// Status is how far a tool got, in the same words for every provider.
type Status string

const (
	Running     Status = "running"
	Completed   Status = "completed"
	Failed      Status = "failed"
	Declined    Status = "declined"
	Interrupted Status = "interrupted"
	// Ended means it is over and the provider does not say how it went.
	Ended Status = "ended"
)

// Tool is one step the agent took. A later Tool with the same item replaces it,
// but an empty Name or Summary keeps the earlier one: a provider can send them
// only once, and a converter remembers nothing. A reader that never saw the name
// shows UnnamedTool.
type Tool struct {
	Item             string      `json:"item"`
	Name             string      `json:"name"`
	Status           Status      `json:"status"`
	Summary          string      `json:"summary,omitempty"`
	SummaryTruncated bool        `json:"summary_truncated,omitempty"`
	ExitCode         *int        `json:"exit_code,omitempty"`
	Output           *ToolOutput `json:"output,omitempty"`
}

// UnnamedTool stands for a name that the reader has not seen.
const UnnamedTool = "tool"

// After returns the tool as a reader shows it that already showed earlier for
// the same item. The zero Tool stands for nothing shown. A summary that only
// repeats the name says nothing.
func (t Tool) After(earlier Tool) Tool {
	if t.Name == "" {
		t.Name = earlier.Name
	}
	if t.Name == "" {
		t.Name = UnnamedTool
	}
	if t.Summary == "" || t.Summary == t.Name {
		t.Summary, t.SummaryTruncated = earlier.Summary, earlier.SummaryTruncated
	}
	return t
}

// ToolOutput is the end of what a finished tool printed.
type ToolOutput struct {
	Tail      string `json:"tail"`
	Bytes     int64  `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// Level says how serious a Notice is.
type Level string

const (
	Warning Level = "warning"
	Error   Level = "error"
)

// Notice is what the provider itself says about the run, not the agent.
type Notice struct {
	Level     Level  `json:"level"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Unknown names a provider item that this release cannot describe.
type Unknown struct {
	Name string `json:"name"`
}

// Unreadable locates a line that could not be converted.
type Unreadable struct {
	Offset int64  `json:"offset"`
	Length int64  `json:"length"`
	Reason string `json:"reason"`
}

type Output struct {
	Kind       Kind        `json:"kind"`
	Text       *Text       `json:"text,omitempty"`
	Tool       *Tool       `json:"tool,omitempty"`
	Notice     *Notice     `json:"notice,omitempty"`
	Unknown    *Unknown    `json:"unknown,omitempty"`
	Unreadable *Unreadable `json:"unreadable,omitempty"`
}

type Emit func(Output) error

// Converter turns one line of captured output into common outputs. It keeps no
// state between lines: the same line always gives the same outputs, so a
// reader can resume inside a line. Revision changes whenever they change.
type Converter struct {
	Revision string
	Convert  func(line providerjson.Value, emit Emit) error
}

// Line converts one line. An empty line says nothing. A line that is not what
// the provider promised gives an Unreadable; an error means reading or emitting
// failed.
func (c Converter) Line(line providerjson.Value, emit Emit) error {
	if line.Start == line.End {
		return nil
	}
	err := line.Validate()
	if err == nil {
		err = c.Convert(line, emit)
	}
	var fault *fieldfault.FieldError
	if !errors.As(err, &fault) {
		return err
	}
	return emit(Output{Kind: KindUnreadable, Unreadable: &Unreadable{Offset: line.Start, Length: line.End - line.Start, Reason: fault.Code}})
}

func EmitTool(tool Tool, emit Emit) error { return emit(Output{Kind: KindTool, Tool: &tool}) }

// EmitNotice sends a JSON string of any length, shortened to MaxSummaryBytes.
func EmitNotice(level Level, value providerjson.Value, emit Emit) error {
	text, truncated, err := Head(value, MaxSummaryBytes)
	if err != nil {
		return err
	}
	return emit(Output{Kind: KindNotice, Notice: &Notice{Level: level, Text: text, Truncated: truncated}})
}

func EmitUnknown(name string, emit Emit) error {
	return emit(Output{Kind: KindUnknown, Unknown: &Unknown{Name: name}})
}
