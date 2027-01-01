// Package conversation turns the records of one watch into what a person reads
// and may do. It is a derived copy: a new watch builds it again, and the task's
// records stay the only authority.
package conversation

import (
	"bytes"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/retention"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Conversation has one writer, which is also its only reader.
type Conversation struct {
	state   *record.State
	end     *record.End
	entries []*Entry
	last    uint64
	cost    int
	trimmed bool

	// The newest entry of each provider item. Text and steps have separate names.
	texts, steps map[string]*Entry
	// questions also holds a question that is open but no longer in entries.
	questions []*Entry
	messages  map[string]*Entry
	// exchanged is the newest question or message. Text that the agent writes
	// after it does not go back above it.
	exchanged    uint64
	orderUnknown bool
}

func New() *Conversation {
	return &Conversation{texts: map[string]*Entry{}, steps: map[string]*Entry{}, messages: map[string]*Entry{}}
}

// Entries lists what is kept, oldest first. The caller must not change them.
func (c *Conversation) Entries() []*Entry { return c.entries }

// Trimmed reports that earlier entries were dropped to bound memory.
func (c *Conversation) Trimmed() bool { return c.trimmed }

// State is nil until the first record.
func (c *Conversation) State() *record.State { return c.state }

// End is nil until the task is proven to have ended.
func (c *Conversation) End() *record.End { return c.end }

// Waiting lists the open questions that nobody answered yet, oldest first.
func (c *Conversation) Waiting() []taskinteraction.InteractionRequest {
	var waiting []taskinteraction.InteractionRequest
	if c.state == nil || c.end != nil {
		return nil
	}
	for _, open := range c.state.Questions {
		asked := c.question(open.Sequence)
		// The state can know a question before its own record arrives.
		if asked != nil && asked.Asked.Reply == "" {
			waiting = append(waiting, open)
		}
	}
	return waiting
}

// Asked returns a question that was asked, unless it is too old to be held here.
func (c *Conversation) Asked(sequence uint64) (request taskinteraction.InteractionRequest, found bool) {
	if asked := c.question(sequence); asked != nil {
		return asked.Asked.Request, true
	}
	return taskinteraction.InteractionRequest{}, false
}

// Has reports that the records hold a message, unless it is too old to be held
// here.
func (c *Conversation) Has(messageID string) bool { return c.messages[messageID] != nil }

// Refuses says why the task takes no message of this kind now. It is empty when
// the task takes one, and also once nothing can be sent any more; see Closed.
func (c *Conversation) Refuses(kind string) taskinteraction.UnavailableReason {
	if c.state == nil {
		return taskinteraction.NotReady
	}
	return c.state.Unavailable[kind]
}

// Closed reports that the task takes no more messages at all.
func (c *Conversation) Closed() bool {
	return c.end != nil || c.state != nil && len(c.state.Unavailable) == 0 && !slices.Contains(c.state.Accepts, "reply") && !slices.Contains(c.state.Accepts, "steer")
}

// Apply adds the next record of the watch.
func (c *Conversation) Apply(sent record.Record) {
	switch {
	case sent.State != nil:
		c.applyState(sent.State)
	case sent.Omitted != nil:
		c.add(&Entry{Kind: Skipped, SkippedBytes: sent.Omitted.StdoutBytes})
	case sent.Output != nil:
		c.applyOutput(*sent.Output)
	case sent.Question != nil:
		c.applyQuestion(*sent.Question)
	case sent.Message != nil:
		c.applyMessage(*sent.Message)
	case sent.Delivery != nil:
		if entry := c.messages[sent.Delivery.MessageID]; entry != nil {
			entry.Sent.Delivery = sent.Delivery.InteractionDelivery
			entry.Version++
		}
	case sent.Result != nil:
		c.applyResult(sent.Result.Data)
	case sent.End != nil:
		c.applyEnd(sent.End)
	}
	c.trim()
}

func (c *Conversation) applyState(state *record.State) {
	c.state = state
	for _, entry := range c.questions {
		if open := c.open(entry.Asked.Request.Sequence); open != entry.Asked.Open {
			entry.Asked.Open = open
			entry.Version++
		}
	}
	c.forgetClosedQuestions()
}

func (c *Conversation) open(sequence uint64) bool {
	return c.state != nil && slices.ContainsFunc(c.state.Questions, func(open taskinteraction.InteractionRequest) bool { return open.Sequence == sequence })
}

func (c *Conversation) applyEnd(end *record.End) {
	c.end = end
	for _, entry := range c.questions {
		if entry.Asked.Open {
			entry.Asked.Open = false
			entry.Version++
		}
	}
	for _, delivery := range slices.Concat(end.Unconfirmed, end.Undelivered) {
		if entry := c.messages[delivery.MessageID]; entry != nil {
			entry.Sent.Delivery = delivery
			entry.Version++
		}
	}
	c.hideRepeatedResult()
	if end.Verdict == task.VerdictRejected {
		c.addRejection(end.Diagnostics)
	}
}

func (c *Conversation) addRejection(reasons []taskdiagnostic.OutputDiagnostic) {
	var texts []string
	for _, reason := range reasons {
		texts = append(texts, reason.Code, reason.Message, reason.Field)
	}
	c.add(&Entry{Kind: Rejected, Reasons: reasons}, texts...)
}

func (c *Conversation) applyQuestion(asked record.Question) {
	c.markPlace(asked.StdoutBytes)
	request := asked.InteractionRequest
	request.Sequence = asked.Sequence
	entry := &Entry{Kind: Question, Asked: Asked{Request: request, Open: c.open(asked.Sequence)}}
	c.add(entry, questionTexts(request)...)
	c.questions = append(c.questions, entry)
	c.exchanged = entry.Number
}

func questionTexts(request taskinteraction.InteractionRequest) []string {
	var texts []string
	for _, question := range request.Questions {
		texts = append(append(texts, question.Text), question.Options...)
		for _, option := range question.Choices {
			texts = append(texts, option.Label, option.Value)
		}
	}
	return texts
}

func (c *Conversation) applyMessage(sent record.Message) {
	c.markPlace(sent.StdoutBytes)
	entry := &Entry{Kind: Message, Sent: Sent{Message: sent.InteractionMessage, Delivery: taskinteraction.InteractionDelivery{MessageID: sent.ID, State: "queued"}}}
	if sent.Kind == "reply" {
		// The journal has one order, so a reply answers the newest such question.
		for _, asked := range slices.Backward(c.questions) {
			if asked.Asked.Request.ID == sent.RequestID {
				asked.Asked.Reply = sent.ID
				asked.Version++
				entry.Sent.Answers = &asked.Asked.Request
				break
			}
		}
	}
	texts := []string{sent.Text}
	for _, values := range sent.Answers {
		texts = append(texts, values...)
	}
	c.add(entry, texts...)
	c.messages[sent.ID] = entry
	c.exchanged = entry.Number
}

// markPlace says once that a question or message may stand elsewhere than it
// happened. Without shown output there is nothing to stand among.
func (c *Conversation) markPlace(place *int64) {
	if place == nil && !c.orderUnknown && c.state != nil && c.state.Output == record.Common {
		c.orderUnknown = true
		c.add(&Entry{Kind: OrderUnknown})
	}
}

func (c *Conversation) question(sequence uint64) *Entry {
	for _, entry := range c.questions {
		if entry.Asked.Request.Sequence == sequence {
			return entry
		}
	}
	return nil
}

func (c *Conversation) applyOutput(output display.Output) {
	switch {
	case output.Text != nil:
		c.applyText(*output.Text)
	case output.Tool != nil:
		c.applyTool(*output.Tool)
	case output.Notice != nil:
		note := Note{Text: output.Notice.Text, Truncated: output.Notice.Truncated, Failure: output.Notice.Level == display.Error}
		c.add(&Entry{Kind: Notice, Note: note}, note.Text)
	case output.Unknown != nil:
		c.add(&Entry{Kind: Undescribed, Note: Note{Text: output.Unknown.Name}}, output.Unknown.Name)
	case output.Unreadable != nil:
		c.add(&Entry{Kind: Undescribed, Note: Note{Text: output.Unreadable.Reason, Failure: true}}, output.Unreadable.Reason)
	}
}

func (c *Conversation) applyText(text display.Text) {
	entry := c.texts[text.Item]
	switch {
	case text.Mode == display.Replace && text.Part == 1 && entry != nil:
		c.discardEarlierParts(entry)
		c.setText(entry, nil)
	case text.Mode == display.Append && entry != nil && entry.Number < c.exchanged:
		entry = nil
	}
	if entry == nil {
		if text.Text == "" {
			return
		}
		entry = &Entry{Kind: Speech, item: text.Item, earlier: c.texts[text.Item]}
		c.add(entry)
		c.texts[text.Item] = entry
	}
	c.extend(entry, []byte(text.Text))
}

// discardEarlierParts removes what an item showed before a question or message
// interrupted it. The finished text stands where the item ended.
func (c *Conversation) discardEarlierParts(entry *Entry) {
	for part := entry.earlier; part != nil; part = part.earlier {
		c.remove(part)
	}
	entry.earlier = nil
}

func (c *Conversation) applyTool(tool display.Tool) {
	entry := c.steps[tool.Item]
	if entry == nil {
		entry = &Entry{Kind: Step, item: tool.Item}
		c.add(entry)
		c.steps[tool.Item] = entry
	}
	entry.Tool = step(tool.After(display.Tool{Name: entry.Tool.Name, Summary: entry.Tool.Summary, SummaryTruncated: entry.Tool.SummaryTruncated}))
	entry.Version++
	c.price(entry, retention.EntryCost(entry.Tool.Name, entry.Tool.Summary, entry.Tool.Tail))
}

func (c *Conversation) applyResult(data []byte) {
	entry := c.newest()
	if entry == nil || entry.Kind != Result {
		entry = &Entry{Kind: Result}
		c.add(entry)
	}
	c.extend(entry, data)
}

// hideRepeatedResult leaves out the agent's last text when the verified result
// says exactly the same.
func (c *Conversation) hideRepeatedResult() {
	result := c.newest()
	if result == nil || result.Kind != Result {
		return
	}
	for _, entry := range slices.Backward(c.entries) {
		if entry.Kind != Speech {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(entry.text), bytes.TrimSpace(result.text)) {
			c.remove(entry)
		}
		return
	}
}
