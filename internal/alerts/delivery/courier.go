// Package delivery sends one alert per question and channel. It claims each
// alert in the task folder before sending it, so a restart never repeats one
// and a crash never hides one.
package delivery

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Records is the task folder. A failed BeginAlerts or ClaimAlert forbids sending.
type Records interface {
	BeginAlerts(ctx context.Context, session alertrecord.Session) error
	ClaimAlert(ctx context.Context, question alertrecord.Question, channel alertrecord.Channel, at time.Time) error
	FinishAlert(ctx context.Context, question alertrecord.Question, channel alertrecord.Channel, state alertrecord.State, at time.Time) error
}

// Options are the effects a Courier uses. Each sender bounds its own time and
// ends early when its context does.
type Options struct {
	TaskID   string
	Provider string
	Records  Records
	Setting  func(context.Context) (setting.Setting, error)
	Desktop  func(context.Context, notice.Notice) (alertrecord.State, error)
	Command  func(context.Context, setting.Command, notice.Notice) (alertrecord.State, error)
	Report   func(error)
}

type entry struct {
	question alertrecord.Question
	deadline time.Time
}

// Courier owns one task's alerts from Begin to Stop. The person's command has
// its own lane, so it cannot delay the desktop alert.
type Courier struct {
	options Options
	mu      sync.Mutex
	changed *sync.Cond
	// asked keeps a few words per question; the journal keeps far more.
	asked   []entry
	stopped bool
	cancel  context.CancelFunc
	workers sync.WaitGroup
}

func New(options Options) *Courier {
	c := &Courier{options: options}
	c.changed = sync.NewCond(&c.mu)
	return c
}

// Begin starts sending. A second Begin, or one after Stop, does nothing.
func (c *Courier) Begin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || c.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.workers.Go(func() { c.open(ctx) })
}

func (c *Courier) Asked(request taskinteraction.InteractionRequest, deadline time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, question := range alertrecord.Questions(request, len(c.asked)) {
		c.asked = append(c.asked, entry{question: question, deadline: deadline})
	}
	c.changed.Broadcast()
}

// Stop ends a running send and joins every worker. Unsent alerts stay unsent.
func (c *Courier) Stop() {
	c.mu.Lock()
	c.stopped = true
	if c.cancel != nil {
		c.cancel()
	}
	c.changed.Broadcast()
	c.mu.Unlock()
	c.workers.Wait()
}

func (c *Courier) open(ctx context.Context) {
	choice, err := c.options.Setting(ctx)
	session := alertrecord.Session{Desktop: choice.Desktop, Command: choice.Command != nil}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		c.report("setting could not be read, so this task sends none", err)
		session = alertrecord.Session{SettingUnreadable: true}
	}
	if err = c.options.Records.BeginAlerts(ctx, session); err != nil {
		if ctx.Err() == nil {
			c.report("record could not be opened, so this task sends none", err)
		}
		return
	}
	if session.Desktop {
		c.workers.Go(func() { c.lane(ctx, alertrecord.Desktop, c.options.Desktop) })
	}
	if session.Command {
		c.workers.Go(func() {
			c.lane(ctx, alertrecord.Command, func(ctx context.Context, n notice.Notice) (alertrecord.State, error) {
				return c.options.Command(ctx, *choice.Command, n)
			})
		})
	}
}

func (c *Courier) lane(ctx context.Context, channel alertrecord.Channel, send func(context.Context, notice.Notice) (alertrecord.State, error)) {
	for next := 0; ; next++ {
		asked, open := c.wait(next)
		if !open {
			return
		}
		if err := c.deliver(ctx, asked, channel, send); err != nil && ctx.Err() == nil {
			c.report(fmt.Sprintf("on %s for question %d of this task", channel, asked.question.Ordinal), err)
		}
	}
}

func (c *Courier) wait(index int) (entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for index >= len(c.asked) && !c.stopped {
		c.changed.Wait()
	}
	if c.stopped {
		return entry{}, false
	}
	return c.asked[index], true
}

func (c *Courier) deliver(ctx context.Context, asked entry, channel alertrecord.Channel, send func(context.Context, notice.Notice) (alertrecord.State, error)) error {
	message, err := notice.New(c.options.TaskID, c.options.Provider, asked.question, asked.deadline)
	if err != nil {
		return err
	}
	if err = c.options.Records.ClaimAlert(ctx, asked.question, channel, time.Now()); err != nil {
		return err
	}
	state, sendErr := send(ctx, message)
	// The send happened, so its result is kept even when the task is ending.
	return errors.Join(sendErr, c.options.Records.FinishAlert(context.WithoutCancel(ctx), asked.question, channel, state, time.Now()))
}

func (c *Courier) report(step string, err error) {
	c.options.Report(fmt.Errorf("delegate: question alert %s: %w", step, err))
}
