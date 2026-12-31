// Package answering leads a person through one request: every question in turn,
// then one reply for all of them, or its end without an answer.
package answering

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
)

// RowKind is what one row under a question does.
type RowKind uint8

const (
	Choice RowKind = iota
	Text
	Skip
	Decline
	Cancel
)

type Row struct {
	Kind RowKind
	// Choice is the position of the choice in its question.
	Choice int
	Label  string
}

// Panel is the place of a person in one request. The answers themselves stay
// with the caller, one for each question.
type Panel struct {
	request  taskinteraction.InteractionRequest
	question int
	row      int
	// asking is the row that has to be confirmed once more.
	asking bool
	closed bool
}

func New(request taskinteraction.InteractionRequest) *Panel { return &Panel{request: request} }

func (p *Panel) Request() taskinteraction.InteractionRequest { return p.request }

// Question returns the current question and its position.
func (p *Panel) Question() (taskinteraction.InteractionQuestion, int) {
	return p.request.Questions[p.question], p.question
}

// Close marks a request that takes no answer any more.
func (p *Panel) Close() { p.closed = true }

func (p *Panel) Closed() bool { return p.closed }

// Confirming reports that Enter once more ends the request without an answer.
func (p *Panel) Confirming() bool { return p.asking }

func (p *Panel) Rows() []Row {
	question, _ := p.Question()
	var rows []Row
	for index, option := range compose.Choices(question) {
		rows = append(rows, Row{Kind: Choice, Choice: index, Label: option.Label})
	}
	if question.FreeText || len(rows) == 0 {
		rows = append(rows, Row{Kind: Text})
	}
	if question.Optional {
		rows = append(rows, Row{Kind: Skip, Label: "Skip this question"})
	}
	if p.request.Dismissible {
		rows = append(rows, Row{Kind: Decline, Label: "Decline to answer"}, Row{Kind: Cancel, Label: "Cancel the question"})
	}
	return rows
}

// Selected returns the row under the cursor and its position.
func (p *Panel) Selected() (Row, int) { return p.Rows()[p.row], p.row }

// Step moves the cursor by some rows.
func (p *Panel) Step(by int) { p.Select(p.row + by) }

func (p *Panel) Select(row int) {
	p.row, p.asking = max(0, min(row, len(p.Rows())-1)), false
}

// Back returns to the question before.
func (p *Panel) Back() { p.show(p.question - 1) }

func (p *Panel) show(question int) {
	p.question, p.row, p.asking = max(0, min(question, len(p.request.Questions)-1)), 0, false
}

// Toggle picks or takes back the choice under the cursor.
func (p *Panel) Toggle(answer compose.Answer) compose.Answer {
	question, _ := p.Question()
	if row, _ := p.Selected(); row.Kind == Choice {
		return answer.Pick(question, row.Choice)
	}
	return answer
}

var errClosed = errors.New("this question takes no answer any more. Esc drops what you wrote")

// Accept takes the row under the cursor for the current question. It changes
// that question's answer and goes on to the next question. After the last one it
// returns the finished reply.
func (p *Panel) Accept(answers []compose.Answer) (*taskinteraction.InteractionMessage, error) {
	if p.closed {
		return nil, errClosed
	}
	question, at := p.Question()
	row, _ := p.Selected()
	switch row.Kind {
	case Decline:
		return p.dismiss(dismissal.Decline), nil
	case Cancel:
		return p.dismiss(dismissal.Cancel), nil
	case Skip:
		answers[at] = compose.Answer{}
	case Choice:
		if !question.Multiple {
			answers[at] = compose.Answer{}.Pick(question, row.Choice)
		}
	case Text:
	}
	if err := explain(question, answers[at]); err != nil {
		return nil, err
	}
	if at < len(p.request.Questions)-1 {
		p.show(at + 1)
		return nil, nil
	}
	for index, earlier := range p.request.Questions {
		if err := explain(earlier, answers[index]); err != nil {
			p.show(index)
			return nil, err
		}
	}
	reply := compose.Reply(p.request, answers)
	return &reply, nil
}

func (p *Panel) dismiss(action string) *taskinteraction.InteractionMessage {
	if !p.asking {
		p.asking = true
		return nil
	}
	p.asking = false
	message := compose.Dismiss(p.request, action)
	return &message
}

// explain says to a person what a question still needs.
func explain(question taskinteraction.InteractionQuestion, answer compose.Answer) error {
	err := compose.Check(question, answer)
	if err == nil {
		return nil
	}
	if question.Multiple {
		return fmt.Errorf("pick %s with Space, then press Enter", amount(question))
	}
	if answer.Empty() {
		return errors.New("this question needs an answer")
	}
	return errors.New("this question does not take that answer")
}

func amount(question taskinteraction.InteractionQuestion) string {
	least, most := max(1, question.MinChoices), question.MaxChoices
	switch {
	case most == 0:
		return fmt.Sprintf("at least %d", least)
	case least == most:
		return fmt.Sprintf("exactly %d", most)
	}
	return fmt.Sprintf("%d to %d", least, most)
}

// Instruction says what the current question takes.
func (p *Panel) Instruction() string {
	question, _ := p.Question()
	var parts []string
	if question.Multiple {
		parts = append(parts, "Pick "+amount(question)+" with Space.")
	}
	if question.Optional {
		parts = append(parts, "You may skip it.")
	}
	return strings.Join(parts, " ")
}
