package conversation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/draft"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/succession"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

type (
	// saved brings the answer to one save.
	saved struct {
		letter    outbox.Letter
		operation uint64
		answer    record.Submission
	}
	// started brings the answer to one continuation.
	started struct {
		task, successor string
		operation       uint64
		result          app.OperationResult
	}
)

// mayWrite says why nothing in the root may be changed any more.
func (p *Pane) mayWrite() error {
	if p.restartRequired {
		return errors.New("an earlier cleanup is not finished; leave and start again")
	}
	if p.options.MayWrite == nil {
		return nil
	}
	return p.options.MayWrite()
}

// maySend tells the person why nothing can be saved now, if that is so.
func (p *Pane) maySend() bool {
	if err := p.mayWrite(); err != nil {
		p.tell("Not sent: "+err.Error(), ui.RoleNegative)
		return false
	}
	if p.task.submit == nil {
		p.tell("Not sent: the task is still being opened. Press Enter again in a moment.", ui.RoleWarning)
		return false
	}
	return true
}

// send gives a message its name and saves it once.
func (p *Pane) send(message taskinteraction.InteractionMessage, question uint64) {
	if !p.maySend() {
		return
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		p.tell("Not sent: "+err.Error(), ui.RoleNegative)
		return
	}
	message.ID, message.Author = id, p.options.Author
	letter := outbox.Letter{Task: p.task.id, Message: message, Question: question}
	if !p.outbox.Post(letter) {
		p.tell("Not sent: an earlier message to this task is not settled yet.", ui.RoleWarning)
		return
	}
	p.save(letter)
}

// save runs apart from the screen, so leaving does not stop it.
func (p *Pane) save(letter outbox.Letter) {
	submit := p.task.submit
	reference := session.Reference{Description: "message " + letter.Message.ID + " to task " + letter.Task, Command: p.inspect("events", letter.Task)}
	answer := record.Submission{MessageID: letter.Message.ID}
	_, err := p.options.Tracker.StartEffect(reference, func(ctx context.Context) session.Disposition {
		answer = submit(ctx, input.Line{Message: letter.Message, QuestionSequence: letter.Question})
		return session.Disposition{Err: submissionError(answer)}
	}, func(operation uint64, _ error) {
		p.options.Publish(saved{letter: letter, operation: operation, answer: answer})
	})
	if err != nil {
		p.outbox.Withdraw(letter.Task)
		p.tell("Not sent: "+err.Error(), ui.RoleNegative)
		return
	}
	delete(p.notices, letter.Task)
}

func submissionError(answer record.Submission) error {
	switch {
	case answer.Error != nil:
		return errors.New(answer.Error.Message)
	case answer.Delivery == nil:
		return errors.New("the save gave no answer")
	}
	return nil
}

func (p *Pane) saved(msg saved) {
	id := msg.letter.Message.ID
	msg.answer.MessageID = id
	switch p.outbox.Answer(msg.letter.Task, msg.answer) {
	case outbox.Saved:
		p.settle(id, msg.operation)
		p.sent(msg.letter)
	case outbox.Refused:
		p.settle(id, msg.operation)
		text := "Not sent: " + msg.answer.Error.Message
		p.notices[msg.letter.Task] = notice{text: text, role: ui.RoleNegative}
		p.elsewhere(msg.letter.Task, text)
	case outbox.Open:
		p.open[id] = append(p.open[id], msg.operation)
		p.elsewhere(msg.letter.Task, "the last message may or may not be saved. Open the task to send it again.")
	case outbox.Ignored:
		p.settle(id, msg.operation)
	}
}

// settle tells the session that a person needs no more guidance about an
// operation, nor about the unclear ones before it. While the screen closes, the
// session itself reports how the last one ended.
func (p *Pane) settle(about string, last ...uint64) {
	settled := p.open[about]
	delete(p.open, about)
	if !p.closing {
		settled = append(settled, last...)
	}
	for _, operation := range settled {
		p.options.Tracker.Acknowledge(operation)
	}
}

// sent drops the draft of a message that the task's records hold.
func (p *Pane) sent(letter outbox.Letter) {
	p.settle(letter.Message.ID)
	delete(p.notices, letter.Task)
	if letter.Question == 0 {
		p.drafts.Put(draft.Place{Task: letter.Task}, compose.Answer{})
	} else {
		p.drafts.ClearAnswer(letter.Task, letter.Question)
	}
	if letter.Task != p.task.id {
		return
	}
	if letter.Question == 0 {
		if p.mode == guiding {
			p.editor.SetText("")
		}
		return
	}
	p.task.answered[letter.Question] = true
	if p.task.panel != nil && p.task.panel.Request().Sequence == letter.Question {
		p.leavePanel()
	}
}

// held returns the message of this task that is not settled, if the person is
// at the place where it was written.
func (p *Pane) held() (state outbox.State, problem string, here bool) {
	letter, state, problem, found := p.outbox.Held(p.task.id)
	if !found {
		return state, "", false
	}
	switch p.mode {
	case guiding:
		here = letter.Question == 0
	case replying:
		here = letter.Question == p.task.panel.Request().Sequence
	case reading, briefing, budgeting, confirming:
	}
	return state, problem, here
}

// locked reports that what is written here is on its way and must not change.
func (p *Pane) locked() bool {
	switch p.mode {
	case briefing, budgeting, confirming:
		_, _, _, starting := p.desk.Held(p.task.id)
		return starting
	case reading, replying, guiding:
	}
	_, _, here := p.held()
	return here
}

// begin starts the new task once. Its name is fixed before anything runs.
func (p *Pane) begin() {
	if err := p.mayWrite(); err != nil {
		p.tell("Not started: "+err.Error(), ui.RoleNegative)
		return
	}
	successor, err := randomid.NewTaskID()
	if err != nil {
		p.tell("Not started: "+err.Error(), ui.RoleNegative)
		return
	}
	task := p.task.id
	if !p.desk.Begin(task, successor) {
		return
	}
	a := uidefaults.Command("continue")
	base := p.options.Base
	a.Root, a.PueueConfig, a.Runner, a.SSHConfig = base.Root, base.PueueConfig, base.Runner, base.SSHConfig
	a.TaskID, a.SuccessorTaskID = task, successor
	a.Config.Budget = p.budget()
	if brief := p.drafts.At(draft.Place{Task: task, Use: draft.Brief}).Text; strings.TrimSpace(brief) != "" {
		a.BriefBytes = []byte(brief)
	}
	reference := session.Reference{Description: fmt.Sprintf("continue task %s as task %s", task, successor), Command: p.inspect("status", successor)}
	var result app.OperationResult
	_, err = p.options.Tracker.StartEffect(reference, func(ctx context.Context) session.Disposition {
		if p.options.MayContinue != nil {
			if refused := p.options.MayContinue(ctx, task); refused != nil {
				result = app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: refused}
				return session.Disposition{Err: refused}
			}
		}
		result = p.options.Backend.Continue(ctx, a)
		if result.Err == nil && result.Response.TaskRecord != "created" {
			result.Err = errors.New("the start gave no clear answer")
		}
		return session.Disposition{Err: result.Err, RestartRequired: result.RestartRequired}
	}, func(operation uint64, _ error) {
		p.options.Publish(started{task: task, successor: successor, operation: operation, result: result})
	})
	if err != nil {
		p.desk.Settle(task, "not_created", "")
		p.tell("Not started: "+err.Error(), ui.RoleNegative)
	}
}

func (p *Pane) budget() string {
	return strings.TrimSpace(p.drafts.At(draft.Place{Task: p.task.id, Use: draft.Budget}).Text)
}

func (p *Pane) started(msg started) {
	p.restartRequired = p.restartRequired || msg.result.RestartRequired
	problem := ""
	if msg.result.Err != nil {
		problem = msg.result.Err.Error()
	}
	switch p.desk.Settle(msg.task, msg.result.Response.TaskRecord, problem) {
	case succession.Created:
		p.settle(msg.successor, msg.operation)
		p.drafts.Put(draft.Place{Task: msg.task, Use: draft.Brief}, compose.Answer{})
		p.drafts.Put(draft.Place{Task: msg.task, Use: draft.Budget}, compose.Answer{})
		p.notices[msg.task] = notice{text: "Continued as task " + msg.successor + "."}
		if p.closing && p.last.TaskID == msg.task {
			p.last = Outcome{TaskID: msg.successor}
		}
		if p.task.id == msg.task && !p.closing {
			p.Open(msg.successor)
			if problem != "" {
				p.tell("The new task was created, but: "+problem, ui.RoleWarning)
			}
		}
	case succession.Refused:
		p.settle(msg.successor, msg.operation)
		text := "Not started: " + problem
		p.notices[msg.task] = notice{text: text, role: ui.RoleNegative}
		p.elsewhere(msg.task, text)
	case succession.Open:
		p.open[msg.successor] = append(p.open[msg.successor], msg.operation)
		p.elsewhere(msg.task, "its continuation "+msg.successor+" may or may not exist: "+problem)
	}
}

func (p *Pane) inspect(command, id string) []string {
	return []string{"delegate", "--root", p.options.Base.Root, command, id, "--json"}
}
