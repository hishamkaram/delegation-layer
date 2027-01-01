package conversation

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Kind says what one entry is and which of its fields is set.
type Kind uint8

const (
	// Speech is what the agent wrote.
	Speech Kind = iota
	// Result is the verified final result.
	Result
	// Rejected says why the task's result was not accepted.
	Rejected
	Step
	Notice
	// Undescribed names provider output that this release cannot show.
	Undescribed
	// Skipped counts earlier output that this watch left out.
	Skipped
	// OrderUnknown stands once where a question or message has no known place
	// among the output.
	OrderUnknown
	Question
	Message
)

// Entry is one thing to read. Number never changes and is never used again.
type Entry struct {
	Number uint64
	Kind   Kind
	// Version changes when anything changed but the end of the text.
	Version int

	Tool         Tool
	Note         Note
	SkippedBytes int64
	// Reasons belong to a Rejected and can be empty.
	Reasons []taskdiagnostic.OutputDiagnostic
	Asked   Asked
	Sent    Sent

	text []byte
	cost int
	// item is the provider's name for a Speech or Step. earlier is what the
	// item showed before a question or message interrupted it.
	item    string
	earlier *Entry
	dropped bool
}

// TextLength and TextFrom give the text of a Speech or Result. It only grows
// while Version stays the same.
func (e *Entry) TextLength() int { return len(e.text) }

func (e *Entry) TextFrom(offset int) string { return string(e.text[offset:]) }

// Tool is one step the agent took.
type Tool struct {
	Name, Status, Summary string
	SummaryTruncated      bool
	// Troubled means that the step did not do what the agent wanted.
	Troubled bool
	ExitCode *int
	// Tail is the end of what the step printed, and Printed how much it was.
	Tail    string
	Printed int64
}

// Note is a Notice, or the name of something Undescribed.
type Note struct {
	Text      string
	Truncated bool
	Failure   bool
}

// Asked is a question and what became of it.
type Asked struct {
	Request taskinteraction.InteractionRequest
	// Open means that the provider still waits. Reply names the message that
	// answered; a question takes only one, even if that one is not delivered.
	Open  bool
	Reply string
}

// Sent is a message to the task and what became of it.
type Sent struct {
	Message taskinteraction.InteractionMessage
	// Answers is the question that a reply answers, if it is known.
	Answers  *taskinteraction.InteractionRequest
	Delivery taskinteraction.InteractionDelivery
}

// maxTail bounds what is kept of a step's output. The logs hold all of it.
const maxTail = 2 << 10

func step(tool display.Tool) Tool {
	shown := Tool{
		Name: tool.Name, Status: string(tool.Status), Summary: tool.Summary, SummaryTruncated: tool.SummaryTruncated, ExitCode: tool.ExitCode,
		Troubled: tool.Status == display.Failed || tool.Status == display.Declined || tool.Status == display.Interrupted,
	}
	if tool.Output != nil {
		shown.Tail, shown.Printed = tail(tool.Output.Tail), tool.Output.Bytes
	}
	return shown
}

func tail(text string) string {
	if len(text) <= maxTail {
		return text
	}
	start := len(text) - maxTail
	for start < len(text) && text[start]&0xc0 == 0x80 {
		start++
	}
	return text[start:]
}
