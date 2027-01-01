package conversation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/draft"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/keeping"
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
		result    outbox.Result
		problem   string
	}
	// started brings the answer to one continuation.
	started struct {
		task, successor string
		operation       uint64
		outcome         succession.Outcome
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
	letter := outbox.Letter{Task: p.task.id, Letter: unsent.Letter{Message: message, Question: question}}
	letter.Drafts = slices.DeleteFunc(p.drafts.Of(p.task.id), func(draft unsent.Draft) bool { return !letter.From(draft.Place) })
	if !p.outbox.Post(letter) {
		p.tell("Not sent: an earlier message to this task is not settled yet.", ui.RoleWarning)
		return
	}
	p.drafts.Drop(p.task.id, letter.From)
	p.save(letter, false)
}

// save runs apart from the screen, so leaving does not stop it. The message is
// kept as unsent first. repeated means that an earlier save of it was unclear.
func (p *Pane) save(letter outbox.Letter, repeated bool) {
	id, submit := letter.Message.ID, p.task.submit
	operate := p.hand(letter.Task, id)
	reference := session.Reference{Description: "message " + id + " to task " + letter.Task, Command: p.inspect("events", letter.Task)}
	// A save that breaks down says nothing.
	done := saved{letter: letter, result: outbox.Open, problem: "the save broke down"}
	_, err := p.options.Tracker.StartEffect(reference, func(ctx context.Context) session.Disposition {
		var failed error
		unfinished := operate(ctx, func(ctx context.Context, refused error) keeping.Fate {
			if failed = refused; refused != nil {
				done.result, done.problem = outbox.Unsaved(repeated), refused.Error()
			} else {
				answer := submit(ctx, input.Line{Message: letter.Message, QuestionSequence: letter.Question})
				failed = submissionError(answer)
				done.result, done.problem = outbox.Judge(answer)
			}
			return fates[done.result]
		})
		return session.Disposition{Err: errors.Join(failed, unfinished)}
	}, func(operation uint64, _ error) {
		done.operation = operation
		p.options.Publish(done)
	})
	if err != nil {
		done.result, done.problem = outbox.Unsaved(repeated), err.Error()
		p.saved(done)
		return
	}
	delete(p.notices, letter.Task)
}

// fates says what each result means for what the message was made from.
var fates = map[outbox.Result]keeping.Fate{outbox.Open: keeping.Unclear, outbox.Saved: keeping.Done, outbox.Refused: keeping.Returned}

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
	task, id := msg.letter.Task, msg.letter.Message.ID
	rest := p.written(task).Without(id, msg.result == outbox.Refused)
	if !p.outbox.Settle(task, id, msg.result, msg.problem) {
		p.settle(id, msg.operation)
		return
	}
	if msg.result == outbox.Open {
		p.open[id] = append(p.open[id], msg.operation)
		p.elsewhere(task, "the last message may or may not be saved. Open the task to send it again.")
		return
	}
	p.settle(id, msg.operation)
	p.drafts.Replace(task, rest.Drafts)
	if msg.result == outbox.Saved {
		p.sent(msg.letter)
		return
	}
	text := "Not sent: " + msg.problem
	p.notices[task] = notice{text: text, role: ui.RoleNegative}
	p.elsewhere(task, text)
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

// sent goes on after a message that the task's records hold.
func (p *Pane) sent(letter outbox.Letter) {
	p.settle(letter.Message.ID)
	delete(p.notices, letter.Task)
	if letter.Task != p.task.id {
		return
	}
	if letter.Question != 0 {
		p.task.answered[letter.Question] = true
		if p.task.panel != nil && p.task.panel.Request().Sequence == letter.Question {
			p.leavePanel()
		}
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
		return p.desk.Held(p.task.id) != nil
	case replying, guiding:
		return p.written(p.task.id).Hides(p.place().Place)
	case reading:
	}
	return false
}

// begin starts the new task once. Its name is fixed before anything runs.
func (p *Pane) begin() {
	if !p.mayStart() {
		return
	}
	successor, err := randomid.NewTaskID()
	if err != nil {
		p.tell("Not started: "+err.Error(), ui.RoleNegative)
		return
	}
	place := draft.Place{Task: p.task.id, Place: p.written(p.task.id).NextBrief()}
	start := unsent.Start{TaskID: successor, Guided: place.Use == unsent.Guidance, Budget: p.limit()}
	if brief := p.drafts.At(place).Text; strings.TrimSpace(brief) != "" {
		start.Brief = brief
	}
	if p.desk.Begin(p.task.id, start) {
		p.drafts.Drop(p.task.id, start.From)
		p.start(start, false)
	}
}

// beginAgain runs an unclear start once more, exactly as it was.
func (p *Pane) beginAgain() {
	if !p.mayStart() {
		return
	}
	if start, again := p.desk.Repeat(p.task.id); again {
		p.start(start, true)
	}
}

func (p *Pane) mayStart() bool {
	err := p.mayWrite()
	if err != nil {
		p.tell("Not started: "+err.Error(), ui.RoleNegative)
	}
	return err == nil
}

// start runs apart from the screen. The start is kept as unsettled first.
// repeated means that an earlier run of it was unclear.
func (p *Pane) start(start unsent.Start, repeated bool) {
	task := p.task.id
	a := uidefaults.Command("continue")
	base := p.options.Base
	a.Root, a.PueueConfig, a.Runner, a.SSHConfig = base.Root, base.PueueConfig, base.Runner, base.SSHConfig
	a.TaskID, a.SuccessorTaskID = task, start.TaskID
	a.Config.Budget = strings.TrimSpace(start.Budget)
	if start.Brief != "" {
		a.BriefBytes = []byte(start.Brief)
	}
	operate := p.hand(task, start.TaskID)
	reference := session.Reference{Description: fmt.Sprintf("continue task %s as task %s", task, start.TaskID), Command: p.inspect("status", start.TaskID)}
	done := started{task: task, successor: start.TaskID, result: app.OperationResult{Err: errors.New("the start broke down")}}
	_, err := p.options.Tracker.StartEffect(reference, func(ctx context.Context) session.Disposition {
		unfinished := operate(ctx, func(ctx context.Context, refused error) keeping.Fate {
			// Keeping the start can take long, so what may change meanwhile is asked
			// after it.
			if refused == nil && p.options.MayContinue != nil {
				refused = p.options.MayContinue(ctx, task)
			}
			if refused != nil {
				done.result = app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: refused}
			} else if done.result = p.options.Backend.Continue(ctx, a); done.result.Err == nil && done.result.Response.TaskRecord != "created" {
				done.result.Err = errors.New("the start gave no clear answer")
			}
			done.outcome = succession.Judge(done.result.Response.TaskRecord, repeated)
			return startFates[done.outcome]
		})
		return session.Disposition{Err: errors.Join(done.result.Err, unfinished), RestartRequired: done.result.RestartRequired}
	}, func(operation uint64, _ error) {
		done.operation = operation
		p.options.Publish(done)
	})
	if err != nil {
		done.outcome, done.result.Err = succession.Judge("not_created", repeated), err
		p.started(done)
		return
	}
	delete(p.notices, task)
}

// startFates says what each outcome means for what the start was made from.
var startFates = map[succession.Outcome]keeping.Fate{succession.Open: keeping.Unclear, succession.Created: keeping.Done, succession.Refused: keeping.Returned}

// startable reports that an unclear start waits for the person.
func (p *Pane) startable() bool {
	held := p.desk.Held(p.task.id)
	return held != nil && held.State == succession.Unclear
}

// giveUp lets the person continue the task in another way.
func (p *Pane) giveUp() {
	task := p.task.id
	start, given := p.desk.GiveUp(task)
	if !given {
		return
	}
	p.drafts.Replace(task, append(p.drafts.Of(task), start.Drafts()...))
	p.settle(start.TaskID)
	p.notices[task] = notice{text: "Given up: task " + start.TaskID + ". This task can be continued in another one."}
}

// limit is the time limit of a new task as it was typed.
func (p *Pane) limit() string { return p.shownAt(draft.At(p.task.id, unsent.Budget)).Text }

func (p *Pane) budget() string { return strings.TrimSpace(p.limit()) }

// brief is what the person was shown as the brief of a new task.
func (p *Pane) brief() string {
	return p.shownAt(draft.Place{Task: p.task.id, Place: p.written(p.task.id).NextBrief()}).Text
}

// reconsider goes back to what is not as the person accepted it any more. A
// refused message, for one, brings its text back at any time.
func (p *Pane) reconsider() {
	if (p.mode == budgeting || p.mode == confirming) && p.brief() != p.accepted {
		p.mode = briefing
	}
}

func (p *Pane) started(msg started) {
	p.restartRequired = p.restartRequired || msg.result.RestartRequired
	problem := ""
	if msg.result.Err != nil {
		problem = msg.result.Err.Error()
	}
	rest := p.written(msg.task).Without(msg.successor, msg.outcome == succession.Refused)
	here := p.desk.Settle(msg.task, msg.successor, msg.outcome, problem)
	if msg.outcome == succession.Open && !here {
		p.settle(msg.successor, msg.operation)
		return
	}
	if msg.outcome == succession.Open {
		p.open[msg.successor] = append(p.open[msg.successor], msg.operation)
		p.elsewhere(msg.task, "its continuation "+msg.successor+" may or may not exist: "+problem)
		return
	}
	p.settle(msg.successor, msg.operation)
	p.drafts.Replace(msg.task, rest.Drafts)
	if msg.outcome == succession.Refused {
		text := "Not started: " + problem
		p.notices[msg.task] = notice{text: text, role: ui.RoleNegative}
		p.elsewhere(msg.task, text)
		return
	}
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
}

func (p *Pane) inspect(command, id string) []string {
	return []string{"delegate", "--root", p.options.Base.Root, command, id, "--json"}
}
