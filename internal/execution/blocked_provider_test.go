package execution

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// documentedLimit is the documented wait. A test must not follow a changed value.
const documentedLimit = 2 * time.Minute

type blockedFixture struct {
	t       *testing.T
	clock   *silenceTestClock
	budget  *budgetOwner
	stopped chan silenceRunStop
}

// newBlockedFixture arms a budget, or none when it is zero.
func newBlockedFixture(t *testing.T, budget time.Duration) *blockedFixture {
	t.Helper()
	clock := newSilenceTestClock()
	return newBlockedFixtureWithClock(t, clock, clock, budget)
}

// newBlockedFixtureWithClock gives the budget owner its own view of the clock.
func newBlockedFixtureWithClock(t *testing.T, clock *silenceTestClock, view expiry.Clock, budget time.Duration) *blockedFixture {
	t.Helper()
	f := &blockedFixture{t: t, clock: clock, stopped: make(chan silenceRunStop, 1)}
	opts := Options{Stopper: silenceTestStopper{prepare: func(deadline time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { f.stopped <- silenceRunStop{deadline, cause}; return nil }, nil
	}}}
	var deadline time.Time
	if budget > 0 {
		deadline = f.clock.Now().Add(budget)
	}
	f.budget = armBudgetUntil(view, deadline, opts)
	if budget > 0 {
		awaitSilenceTimer(t, f.clock)
	}
	t.Cleanup(func() { f.budget.complete(opts); runfixture.Require(t, f.budget.await()) })
	return f
}

func (f *blockedFixture) requireStop(cause string, deadline time.Time) {
	f.t.Helper()
	select {
	case stop := <-f.stopped:
		if stop.cause != cause || !stop.deadline.Equal(deadline) {
			f.t.Fatalf("stop=%+v, want %s at %s", stop, cause, deadline)
		}
	case <-time.After(hanglimit.Duration):
		f.t.Fatalf("no %s stop", cause)
	}
}

// requireNoStop joins the timer owner first, so no stop can come later.
func (f *blockedFixture) requireNoStop() {
	f.t.Helper()
	f.budget.complete(Options{})
	runfixture.Require(f.t, f.budget.await())
	select {
	case stop := <-f.stopped:
		f.t.Fatalf("stopped a provider that went on: %+v", stop)
	default:
	}
}

func (f *blockedFixture) awaitDropped() {
	f.t.Helper()
	select {
	case <-f.clock.stopped:
	case <-time.After(hanglimit.Duration):
		f.t.Fatal("the blocked limit stayed armed")
	}
}

func TestABlockedProviderEndsAfterAFixedLimitWithoutABudget(t *testing.T) {
	f := newBlockedFixture(t, 0)
	limit := f.clock.Now().Add(documentedLimit)
	f.budget.providerBlocked()
	if armed := awaitSilenceTimer(t, f.clock); !armed.Equal(limit) {
		t.Fatalf("limit=%s, want %s", armed, limit)
	}
	f.clock.advance(documentedLimit - time.Second)
	f.budget.providerBlocked()
	f.clock.advance(time.Second)
	f.requireStop("recovery", limit)
}

// lateTimerClock lets time pass between the choice of a duration and the start of
// its timer.
type lateTimerClock struct {
	*silenceTestClock
	late time.Duration
}

func (c lateTimerClock) NewTimer(d time.Duration) expiry.Timer {
	c.advance(c.late)
	return c.silenceTestClock.NewTimer(d)
}

func TestALimitThatPassesWhileItsTimerStartsStillEndsTheProvider(t *testing.T) {
	clock := newSilenceTestClock()
	f := newBlockedFixtureWithClock(t, clock, lateTimerClock{clock, documentedLimit}, 0)
	limit := clock.Now().Add(documentedLimit)
	f.budget.providerBlocked()
	f.requireStop("recovery", limit)
}

func TestAProviderThatGoesOnDropsTheLimit(t *testing.T) {
	f := newBlockedFixture(t, 0)
	f.budget.providerBlocked()
	awaitSilenceTimer(t, f.clock)
	f.budget.providerResumed()
	f.awaitDropped()
	f.clock.advance(2 * documentedLimit)
	f.requireNoStop()
}

func TestAProviderThatBlocksAgainGetsAFullLimit(t *testing.T) {
	f := newBlockedFixture(t, 0)
	f.budget.providerBlocked()
	awaitSilenceTimer(t, f.clock)
	f.budget.providerResumed()
	f.awaitDropped()
	f.clock.advance(2 * documentedLimit)
	limit := f.clock.Now().Add(documentedLimit)
	f.budget.providerBlocked()
	if armed := awaitSilenceTimer(t, f.clock); !armed.Equal(limit) {
		t.Fatalf("limit=%s, want %s", armed, limit)
	}
	f.clock.advance(documentedLimit)
	f.requireStop("recovery", limit)
}

func TestAnExitedProviderIsNotStoppedAsBlocked(t *testing.T) {
	f := newBlockedFixture(t, 0)
	f.budget.providerBlocked()
	awaitSilenceTimer(t, f.clock)
	f.budget.providerWaited(Options{})
	f.awaitDropped()
	// Its last output can still arrive after it exited.
	f.budget.providerBlocked()
	f.clock.advance(2 * documentedLimit)
	f.requireNoStop()
}

// passUndelivered moves the clock without delivering the timer.
func (f *blockedFixture) passUndelivered(now time.Time) {
	f.clock.mu.Lock()
	defer f.clock.mu.Unlock()
	f.clock.now = now
}

func TestGoingOnOrExitingLateCannotReviveABlockedProvider(t *testing.T) {
	for name, late := range map[string]func(*budgetOwner){
		"goes on": (*budgetOwner).providerResumed,
		"exits":   func(b *budgetOwner) { b.providerWaited(Options{}) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newBlockedFixture(t, 0)
			limit := f.clock.Now().Add(documentedLimit)
			f.budget.providerBlocked()
			awaitSilenceTimer(t, f.clock)
			f.passUndelivered(limit)
			late(f.budget)
			f.requireStop("recovery", limit)
		})
	}
}

func TestExitingLateCannotReviveASilentProvider(t *testing.T) {
	f := newBlockedFixture(t, time.Hour)
	f.budget.configureOutputSilence(time.Minute)
	limit := f.clock.Now().Add(time.Minute)
	f.budget.providerStarted()
	awaitSilenceTimer(t, f.clock)
	f.passUndelivered(limit)
	f.budget.providerWaited(Options{})
	f.requireStop(silencepolicy.StopCauseOutputSilence, limit)
}

func TestLimitsOfTheUserWinOverTheBlockedLimit(t *testing.T) {
	t.Run("budget", func(t *testing.T) {
		f := newBlockedFixture(t, documentedLimit)
		deadline := f.clock.Now().Add(documentedLimit)
		f.budget.providerBlocked()
		awaitSilenceTimer(t, f.clock)
		f.clock.advance(documentedLimit)
		f.requireStop("budget", deadline)
	})
	t.Run("output silence", func(t *testing.T) {
		f := newBlockedFixture(t, time.Hour)
		deadline := f.clock.Now().Add(documentedLimit)
		f.budget.configureOutputSilence(documentedLimit)
		f.budget.providerStarted()
		awaitSilenceTimer(t, f.clock)
		f.budget.providerBlocked()
		awaitSilenceTimer(t, f.clock)
		f.clock.advance(documentedLimit)
		f.requireStop(silencepolicy.StopCauseOutputSilence, deadline)
	})
}

// closingProtocol reports "late", a question that comes once the input is
// closed, and "late refused", which it also answers. "send" writes a frame that the
// project check then refuses, "failed" ends the turn without a result, "settled"
// completes it without ending it, and "restarted" takes that back. first is a frame
// that opens the conversation.
type closingProtocol struct {
	userfixture.Protocol
	first  string
	refuse atomic.Bool
}

func (p *closingProtocol) Start([]byte) ([][]byte, error) {
	if p.first == "" {
		return nil, nil
	}
	return [][]byte{[]byte(p.first)}, nil
}

func (p *closingProtocol) Receive(line []byte) (transport.InteractionUpdate, error) {
	switch string(line) {
	case "late":
		return transport.InteractionUpdate{}, nil
	case "send":
		p.refuse.Store(true)
		return transport.InteractionUpdate{Outbound: [][]byte{[]byte("frame")}}, nil
	case "failed":
		return transport.InteractionUpdate{Done: true}, nil
	case "settled":
		p.Done = true
		return transport.InteractionUpdate{}, nil
	case "restarted":
		p.Done = false
		return transport.InteractionUpdate{}, nil
	case "late refused":
		return transport.InteractionUpdate{Outbound: [][]byte{[]byte("no")}}, nil
	default:
		return p.Protocol.Receive(line)
	}
}

// projectFixture is a project whose check refuses once, so that only the writer
// sees the failure, and a lifetime that adds nothing.
type projectFixture struct{ protocol *closingProtocol }

func (p projectFixture) WithProjectDirectory(_ context.Context, start func(*os.File, taskconnector.ProjectLaunchContext) error) error {
	return start(nil, taskconnector.ProjectLaunchContext{})
}

func (projectFixture) StartCommand(_ *exec.Cmd, start func() error) error { return start() }
func (projectFixture) StartProjectCommand(_ *exec.Cmd, _ *os.File, _ taskconnector.ProjectLaunchContext, start func() error) error {
	return start()
}
func (projectFixture) FinishCommand(context.Context, *exec.Cmd) error { return nil }
func (projectFixture) Terminate(context.Context) error                { return nil }
func (projectFixture) CloseTask(context.Context) error                { return nil }

func (p projectFixture) ValidateProject(context.Context) error {
	if p.protocol.refuse.CompareAndSwap(true, false) {
		return errors.New("the project changed")
	}
	return nil
}

func (p *closingProtocol) ObserveClosing(v providerjson.Value) transport.Progress {
	if line, err := v.Raw(64); err != nil || !strings.HasPrefix(string(line), "late") {
		return transport.ProgressUnchanged
	}
	return transport.ProgressBlocked
}

func TestAQuestionStartsTheLimitOnlyOnceTheInputIsClosed(t *testing.T) {
	c := newClosingInvocation(t)
	c.print("settled")
	c.print("late")
	c.requireLimit(false)
	c.inputClosed.Store(true)
	c.print("late")
	c.requireLimit(true)
}

func TestOnlyAFailedConversationKeepsTheLimit(t *testing.T) {
	c := newClosingInvocation(t)
	c.print("blocked")
	c.requireLimit(true)
	c.print("resumed")
	c.requireLimit(false)
	// Output from before the failure can still arrive after it.
	c.failed = true
	c.print("resumed")
	c.requireLimit(true)
}

func TestAWriterThatEndsStartsTheLimitOnlyAfterAFailure(t *testing.T) {
	refused := errors.New("the project changed")
	for name, test := range map[string]struct {
		protocol transport.InteractionProtocol
		fault    error
		want     bool
	}{
		"the write was refused":                 {&closingProtocol{}, refused, true},
		"the provider closed its end":           {&closingProtocol{}, syscall.EPIPE, true},
		"a run that settled closed its end":     {&closingProtocol{Protocol: userfixture.Protocol{Done: true}}, syscall.EPIPE, false},
		"a provider without a closing observer": {&userfixture.Protocol{}, refused, true},
	} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			c.protocol, c.user, c.budget = test.protocol, test.protocol, newBlockedFixture(t, 0).budget
			c.writeFault = test.fault
			close(c.writerDone)
			runfixture.Require(t, c.writerEnded())
			c.limitProvider()
			closingInvocation{c, t}.requireLimit(test.want)
		})
	}
}

// The turn's end and the writer's end arrive in either order.
func TestAWriterThatEndsAfterTheTurnStartsTheSameLimit(t *testing.T) {
	for name, test := range map[string]struct {
		fault error
		want  bool
	}{
		"the write was refused":       {errors.New("the project changed"), true},
		"the provider closed its end": {syscall.EPIPE, false},
		"every frame was written":     {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			protocol := &closingProtocol{}
			c.protocol, c.user, c.budget = protocol, protocol, newBlockedFixture(t, 0).budget
			ended := closingInvocation{c, t}
			ended.print("done")
			ended.requireLimit(false)
			c.writeFault = test.fault
			close(c.writerDone)
			runfixture.Require(t, c.writerEnded())
			c.limitProvider()
			ended.requireLimit(test.want)
		})
	}
}

func TestATurnThatEndsStartsTheLimitOnlyAfterAFailure(t *testing.T) {
	for line, want := range map[string]bool{"done": false, "failed": true} {
		t.Run(line, func(t *testing.T) {
			_, c := preparedInteraction(t)
			protocol := &closingProtocol{}
			c.protocol, c.user, c.budget = protocol, protocol, newBlockedFixture(t, 0).budget
			ended := closingInvocation{c, t}
			ended.print(line)
			ended.requireLimit(want)
		})
	}
}

// The output can end before the writer does, and both before the process.
func TestTheEndOfTheOutputStartsTheLimitOnlyAfterAFailure(t *testing.T) {
	for name, test := range map[string]struct {
		output string
		want   bool
	}{
		"the turn finished":                       {"done\n", false},
		"the turn never ended":                    {"", true},
		"the turn failed":                         {"failed\n", true},
		"a write was refused beside the turn end": {"send\ndone\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			protocol := &closingProtocol{}
			c.protocol, c.user, c.validateProject = protocol, protocol, projectFixture{protocol}.ValidateProject
			c.start(newBlockedFixture(t, 0).budget, clockfixture.NewManual(), nil)
			c.Observe([]byte(test.output))
			c.endOutput(nil)
			<-c.done
			closingInvocation{c, t}.requireLimit(test.want)
		})
	}
}

// The limit is what ends a project check that hangs, so it cannot wait for it.
func TestTheLimitDoesNotWaitForAHangingWriter(t *testing.T) {
	_, c := preparedInteraction(t)
	protocol, f := &closingProtocol{}, newBlockedFixture(t, 0)
	c.protocol, c.user = protocol, protocol
	c.validateProject = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	c.start(f.budget, clockfixture.NewManual(), nil)
	c.Observe([]byte("send\n"))
	c.endOutput(nil)
	limit := awaitSilenceTimer(t, f.clock)
	f.clock.advance(documentedLimit)
	f.requireStop("recovery", limit)
	<-c.done
}

// A provider that reads nothing cannot go on, unless its turn was about to end.
func TestAProviderThatClosesItsInputHasTheLimitUntilItsTurnEnds(t *testing.T) {
	for name, test := range map[string]struct {
		output string
		want   bool
	}{
		"the turn finished":    {"done\n", false},
		"the turn never ended": {"", true},
		"the turn failed":      {"failed\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := lostInputFixture(t)
			c.Observe([]byte(test.output))
			c.endOutput(nil)
			<-c.done
			c.requireLimit(test.want)
		})
	}
}

// lostInputFixture runs the engine for a provider that closed its input before it
// read the first frame. The limit has already started.
func lostInputFixture(t *testing.T) (closingInvocation, *blockedFixture) {
	t.Helper()
	invocation, c := preparedInteraction(t)
	protocol, f := &closingProtocol{first: "handshake"}, newBlockedFixture(t, 0)
	c.protocol, c.user = protocol, protocol
	runfixture.Require(t, invocation.stdin.Close())
	unread, err := os.Open(os.DevNull)
	runfixture.Require(t, err)
	invocation.stdin = unread
	c.start(f.budget, clockfixture.NewManual(), nil)
	awaitSilenceTimer(t, f.clock)
	return closingInvocation{c, t}, f
}

// Pi ends a run without Done: it settles, and may ask or start another run then.
func TestTheLimitAfterALostInputFollowsTheStateOfTheRun(t *testing.T) {
	for name, test := range map[string]struct {
		output string
		want   bool
	}{
		"the run settled":                   {"settled\n", false},
		"it asked after it settled":         {"settled\nlate refused\n", true},
		"it settled, ran again and settled": {"settled\nrestarted\nsettled\n", false},
		"the run went on past a question":   {"late refused\nsettled\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := lostInputFixture(t)
			for _, line := range strings.Split(strings.TrimSuffix(test.output, "\n"), "\n") {
				runfixture.Require(t, c.ObserveRecord(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))}))
			}
			c.endOutput(nil)
			<-c.done
			c.requireLimit(test.want)
		})
	}
	t.Run("another run hangs", func(t *testing.T) {
		c, f := lostInputFixture(t)
		c.Observe([]byte("settled\n"))
		c.Observe([]byte("restarted\n"))
		awaitSilenceTimer(t, f.clock)
		c.requireLimit(true)
		c.endOutput(nil)
		<-c.done
	})
}

func TestOutputThatCannotBeSavedStartsTheLimitAfterAFinishedTurn(t *testing.T) {
	_, c := preparedInteraction(t)
	c.start(newBlockedFixture(t, 0).budget, clockfixture.NewManual(), nil)
	c.Observe([]byte("done\n"))
	// The writer ends once the engine has seen the end of the turn.
	<-c.writerDone
	c.endOutput(errors.New("disk full"))
	<-c.done
	closingInvocation{c, t}.requireLimit(true)
}

// The output of a finished turn can end while the project check still runs.
func TestAWriteRefusedAfterTheConversationStartsTheLimit(t *testing.T) {
	_, c := preparedInteraction(t)
	protocol, f := &closingProtocol{first: "frame"}, newBlockedFixture(t, 0)
	c.protocol, c.user = protocol, protocol
	ended := make(chan struct{})
	c.validateProject = func(context.Context) error {
		<-ended
		return errors.New("the project changed")
	}
	c.start(f.budget, clockfixture.NewManual(), nil)
	c.Observe([]byte("done\n"))
	c.endOutput(nil)
	<-c.protocolDone
	closingInvocation{c, t}.requireLimit(false)
	close(ended)
	<-c.done
	closingInvocation{c, t}.requireLimit(true)
}

// Every provider must close after a failed conversation, whatever its protocol adds.
func TestAFailedConversationStartsTheLimitForEveryProtocol(t *testing.T) {
	for name, user := range map[string]bool{"interactive": true, "machine": false} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			protocol := &userfixture.Protocol{}
			c.protocol, c.user = protocol, nil
			if user {
				c.user = protocol
			}
			c.start(newBlockedFixture(t, 0).budget, clockfixture.NewManual(), nil)
			c.Observe([]byte("unknown\n"))
			c.endOutput(nil)
			<-c.done
			closingInvocation{c, t}.requireLimit(true)
		})
	}
}

// The command that saved a stop can end before it stops anything.
func TestASavedStopStartsTheLimit(t *testing.T) {
	_, c := preparedInteraction(t)
	c.budget = newBlockedFixture(t, 0).budget
	runfixture.Require(t, c.consume([]byte("ready\n")))
	stop, err := c.td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	runfixture.Require(t, err)
	runfixture.Require(t, stop.Release())
	runfixture.Require(t, c.pollInbox())
	c.limitProvider()
	closingInvocation{c, t}.requireLimit(true)
}

// stopProofFault fails the proof that a saved stop is durable while it is on.
type stopProofFault struct {
	faultfixture.BaseFaultInjector
	on atomic.Bool
}

func (f *stopProofFault) OnDirBarrier(path string) error {
	if f.on.Load() && filepath.Base(path) == "stop" {
		return errors.New("injected stop directory barrier failure")
	}
	return nil
}

// A crash can still remove a stop that is only visible, so it ends nothing.
func TestAStopThatIsNotProvenDurableEndsNothing(t *testing.T) {
	fault := &stopProofFault{}
	_, c := preparedInteraction(t, fault)
	c.budget = newBlockedFixture(t, 0).budget
	runfixture.Require(t, c.consume([]byte("ready\n")))
	stop, err := c.td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	runfixture.Require(t, err)
	runfixture.Require(t, stop.Release())
	for _, proven := range []bool{false, false, true} {
		fault.on.Store(!proven)
		runfixture.Require(t, c.pollInbox())
		c.limitProvider()
		if c.finished != proven || c.inputClosed.Load() != proven {
			t.Fatalf("proven=%t: finished=%t, input closed=%t", proven, c.finished, c.inputClosed.Load())
		}
		closingInvocation{c, t}.requireLimit(proven)
	}
}

// The wall clock runs on while a machine sleeps, and the budget does not. The
// deadline then closes the inbox, but the budget alone ends the task.
func TestADeadlineThatOnlyTheWallClockPassedStartsNoLimit(t *testing.T) {
	_, c := preparedInteraction(t)
	c.budget = newBlockedFixture(t, time.Hour).budget // its clock is in the past
	runfixture.Require(t, c.consume([]byte("ready\n")))
	runfixture.Require(t, c.pollInbox())
	c.limitProvider()
	if !c.inputClosed.Load() {
		t.Fatal("the deadline did not close the inbox")
	}
	closingInvocation{c, t}.requireLimit(false)
}

// lateStartFault is a lifetime whose own step fails after the provider started.
type lateStartFault struct{ projectFixture }

func (lateStartFault) StartCommand(_ *exec.Cmd, start func() error) error {
	return errors.Join(start(), errors.New("the lifetime failed after the start"))
}

// The provider runs, but no conversation begins. Only the limit can end it.
func TestAStartThatFailsAfterTheProviderRunsStartsTheLimit(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, _ *Plan) {
		meta.RequestedConfig.Interactive = true
		meta.RequestedConfig.Budget = "1h0m0s"
	})
	clock := newSilenceTestClock()
	exited, stopped := make(chan struct{}), make(chan string, 1)
	protocol := &closingProtocol{}
	opts := Options{Clock: clock, Interaction: protocol, Lifetime: lateStartFault{projectFixture{protocol}}, Hooks: Hooks{
		Wait: func(cmd *exec.Cmd) error {
			<-exited
			return cmd.Wait()
		},
	}, Stopper: silenceTestStopper{prepare: func(_ time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { stopped <- cause; close(exited); return nil }, nil
	}}}
	done := make(chan outcome.Result, 1)
	go func() { done <- Run(td, permit, plan, opts) }()
	awaitBlockedLimit(t, clock)
	clock.advance(documentedLimit)
	select {
	case result := <-done:
		if result.Error == nil || result.Outcome != nil {
			t.Fatalf("a failed start was accepted: %+v", result)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("a provider without a conversation did not end")
	}
	if cause := <-stopped; cause != "recovery" {
		t.Fatalf("cause=%q", cause)
	}
}

type closingInvocation struct {
	*interactiveInvocation
	t *testing.T
}

func newClosingInvocation(t *testing.T) closingInvocation {
	t.Helper()
	protocol := &closingProtocol{}
	return closingInvocation{&interactiveInvocation{protocol: protocol, user: protocol, budget: newBlockedFixture(t, 0).budget}, t}
}

func (c closingInvocation) print(line string) {
	c.t.Helper()
	runfixture.Require(c.t, c.consumeRecord(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))}))
	c.limitProvider()
}

func (c closingInvocation) requireLimit(want bool) {
	c.t.Helper()
	c.budget.mu.Lock()
	defer c.budget.mu.Unlock()
	if got := !c.budget.blockedDeadline.IsZero(); got != want {
		c.t.Fatalf("limit=%t, want %t", got, want)
	}
}

func TestRunSealsWhyItEndedABlockedProvider(t *testing.T) {
	// A failed conversation needs no further question to start the limit.
	for name, closing := range map[string]closingOutput{
		"it asked after its turn":          {before: "done\n", after: "late\n"},
		"the protocol refused":             {before: "unknown\n"},
		"the writer failed":                {before: "send\n"},
		"its turn failed":                  {before: "failed\n"},
		"its output ended before its turn": {ends: true},
	} {
		t.Run(name, func(t *testing.T) { requireBlockedProviderSeal(t, closing) })
	}
}

// closingOutput is what a provider prints before and after Delegate closes its
// input, or that it ends its output while the input is still open.
type closingOutput struct {
	before, after string
	ends          bool
}

func (o closingOutput) print(dst io.Writer, src io.Reader, goOn, exited <-chan struct{}) error {
	if _, err := io.WriteString(dst, "blocked\n"); err != nil {
		return err
	}
	<-goOn
	if _, err := io.WriteString(dst, "resumed\n"+o.before); err != nil || o.ends {
		return err
	}
	// The fixture process ends when its input does.
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}
	if _, err := io.WriteString(dst, o.after); err != nil {
		return err
	}
	<-exited
	return nil
}

// requireBlockedProviderSeal runs a provider that asks, goes on after half the
// limit, and never exits by itself once Delegate has closed its input.
func requireBlockedProviderSeal(t *testing.T, closing closingOutput) {
	t.Helper()
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, _ *Plan) {
		meta.RequestedConfig.Interactive = true
		meta.RequestedConfig.Budget = "1h0m0s"
	})
	clock := newSilenceTestClock()
	exited, goOn, stopped := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	protocol := &closingProtocol{}
	opts := Options{Clock: clock, Interaction: protocol, project: projectFixture{protocol}, Lifetime: projectFixture{protocol}, Hooks: Hooks{
		Wait: func(cmd *exec.Cmd) error {
			<-exited
			return cmd.Wait()
		},
		Capture: func(name string, dst io.Writer, src io.Reader) error {
			if name == "stdout" {
				return closing.print(dst, src, goOn, exited)
			}
			_, err := io.Copy(dst, src)
			return err
		},
	}, Stopper: silenceTestStopper{prepare: func(_ time.Time, cause string) (expiry.BudgetRequest, error) {
		return func(context.Context) error { stopped <- cause; close(exited); return nil }, nil
	}}}
	done := make(chan outcome.Result, 1)
	go func() { done <- Run(td, permit, plan, opts) }()
	awaitBlockedLimit(t, clock)
	clock.advance(documentedLimit / 2)
	close(goOn)
	awaitBlockedLimit(t, clock)
	clock.advance(documentedLimit)
	select {
	case result := <-done:
		runfixture.Require(t, result.Error)
		runfixture.Require(t, result.StopError)
	case <-time.After(hanglimit.Duration):
		t.Fatal("a blocked provider did not end")
	}
	if cause := <-stopped; cause != "recovery" {
		t.Fatalf("cause=%q", cause)
	}
	data, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, json.Unmarshal(data, &seal))
	const want = "provider neither went on nor closed in time"
	if seal.Error != want {
		t.Fatalf("seal=%+v", seal)
	}
	if records, err := td.ReadStopRecords(); err != nil || len(records) != 0 {
		t.Fatalf("stop records=%+v %v", records, err)
	}
}

// awaitBlockedLimit waits for a full limit from now and skips other timers.
func awaitBlockedLimit(t *testing.T, clock *silenceTestClock) {
	t.Helper()
	limit := clock.Now().Add(documentedLimit)
	for !awaitSilenceTimer(t, clock).Equal(limit) {
	}
}
