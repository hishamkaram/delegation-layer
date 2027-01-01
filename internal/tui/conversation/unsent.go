package conversation

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/following"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/keeping"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// keepEvery is how much writing a crash can lose at most.
const keepEvery = time.Second

type (
	// due says that the text of a task has waited long enough.
	due struct{ task string }
	// kept brings the answer to one save of unsent text.
	kept struct {
		task      string
		operation uint64
		err       error
	}
)

// copied is what the pane knows about the kept text of one task.
type copied struct {
	keeping.Copy
	// waiting means that a save will begin within a second.
	waiting bool
	// newest and failed are operations: the newest save, and the last one that
	// failed. Saves end beside the screen.
	newest, failed atomic.Uint64
}

func (p *Pane) copyOf(task string) *copied {
	if p.copies[task] == nil {
		p.copies[task] = &copied{}
	}
	return p.copies[task]
}

// opened takes what an earlier window left. No record of the task has come before,
// so the person cannot have written anything yet.
func (p *Pane) opened(msg following.Opening) {
	p.task.submit = msg.Submit
	left := p.copyOf(p.task.id).Take()
	var news []string
	role := ui.RoleNeutral
	if !left.Written.Empty() {
		p.takeOver(left.Written)
		// The screen shows what is unclear in its own place.
		if !left.Written.Unclear() {
			news = append(news, "Text that you did not send before is still here. Tab goes to it.")
		}
	}
	if left.More {
		news = append(news, "There is more that you did not send: it comes when you open the task again after this is sent or deleted, or in a second window.")
	}
	if left.Unread != nil {
		role = ui.RoleNegative
		news = append(news, "Something that was not sent before cannot be read: "+left.Unread.Error())
	}
	if len(news) > 0 {
		p.tell(strings.Join(news, " "), role)
	}
}

func (p *Pane) takeOver(left unsent.Written) {
	p.drafts.Replace(p.task.id, left.Drafts)
	if left.Letter != nil {
		p.outbox.Restore(outbox.Letter{Task: p.task.id, Letter: *left.Letter})
	}
	if left.Start != nil {
		p.desk.Restore(p.task.id, *left.Start)
	}
}

// written is everything that the window holds for a task and nobody else has.
func (p *Pane) written(task string) unsent.Written {
	return unsent.Written{Drafts: p.drafts.Of(task), Letter: p.outbox.Unsettled(task), Start: p.desk.Unsettled(task)}
}

// keepUp makes sure that what changed for a task is kept soon.
func (p *Pane) keepUp(task string) {
	held := p.copies[task]
	if held == nil {
		return
	}
	if !held.Want(p.written(task)) || held.waiting || p.closing {
		return
	}
	_, err := p.options.Tracker.Start(session.Read, session.Reference{Description: "waiting to keep unsent text"}, func(ctx context.Context) error {
		timer := time.NewTimer(keepEvery)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		return nil
	}, func(uint64, error) { p.options.Publish(due{task: task}) })
	held.waiting = err == nil
}

// keep saves the unsent text of a task beside the screen. A newer save keeps all
// that an older one could not, so only the newest reports that it failed.
func (p *Pane) keep(task string) {
	held := p.copies[task]
	reference := session.Reference{Description: "keeping the unsent text of task " + task}
	newest, err := p.options.Tracker.StartEffect(reference, func(ctx context.Context) session.Disposition {
		return session.Disposition{Err: held.Save(ctx), Routine: true}
	}, func(operation uint64, err error) {
		if err != nil {
			held.failed.Store(operation)
			if held.newest.Load() > operation {
				p.options.Tracker.Acknowledge(operation)
			}
		}
		p.options.Publish(kept{task: task, operation: operation, err: err})
	})
	if err != nil {
		p.kept(kept{task: task, err: err})
		return
	}
	held.newest.Store(newest)
	if older := held.failed.Load(); older != 0 && older < newest {
		p.options.Tracker.Acknowledge(older)
	}
}

// keepAll saves at once what would otherwise still wait, and again what the last
// save did not keep.
func (p *Pane) keepAll() {
	for task, held := range p.copies {
		if held.Want(p.written(task)) {
			p.keep(task)
		}
	}
}

func (p *Pane) kept(msg kept) {
	if msg.err == nil {
		return
	}
	// While the screen closes, the session itself reports the failure. Otherwise the
	// next key or the end of the screen tries again.
	if !p.closing {
		p.options.Tracker.Acknowledge(msg.operation)
	}
	text := "What you write is not kept after you leave: " + msg.err.Error()
	p.notices[msg.task] = notice{text: text, role: ui.RoleWarning}
	p.elsewhere(msg.task, text)
}

// hand gives an operation what the window holds. The operation itself then runs
// beside the screen, as keeping.Copy.Operate says.
func (p *Pane) hand(task, id string) func(context.Context, keeping.Run) error {
	held := p.copyOf(task)
	held.Want(p.written(task))
	return func(ctx context.Context, run keeping.Run) error {
		if err := held.Operate(ctx, id, run); err != nil {
			return fmt.Errorf("the next window will not know how this ended, and what else you wrote for task %s may not be kept: %w", task, err)
		}
		return nil
	}
}
