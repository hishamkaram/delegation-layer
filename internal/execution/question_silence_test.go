package execution

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const questionSilence = 10 * time.Second

// questionFixture runs the real engine and clock owner. The budget clock and
// the inbox clock are separate, so a test decides when each one moves.
type questionFixture struct {
	t       *testing.T
	run     *invocation
	engine  *interactiveInvocation
	budget  *budgetOwner
	clock   *silenceTestClock
	inbox   clockfixture.Manual
	stopped chan silenceRunStop
	input   *bufio.Reader
	// readingStopped is set once the provider no longer reads its input.
	readingStopped bool
}

func newQuestionFixture(t *testing.T, encodeFault error) *questionFixture {
	t.Helper()
	invocation, engine := preparedInteraction(t)
	protocol, ok := engine.user.(*userfixture.Protocol)
	if !ok {
		t.Fatalf("unexpected fixture protocol %T", engine.user)
	}
	protocol.EncodeFault = encodeFault
	f := &questionFixture{
		t: t, run: invocation, engine: engine, clock: newSilenceTestClock(), inbox: clockfixture.NewManual(),
		stopped: make(chan silenceRunStop, 1), input: bufio.NewReader(invocation.stdin),
	}
	// The inbox checks the recorded deadline against the host's real time.
	f.clock.now = time.Now().UTC().Round(0)
	opts := Options{Stopper: silenceTestStopper{prepare: func(deadline time.Time, cause string) (expiry.BudgetRequest, error) {
		f.stopped <- silenceRunStop{deadline, cause}
		return func(context.Context) error { return nil }, nil
	}}}
	f.budget, _ = armBudget(f.clock, time.Minute, opts)
	awaitSilenceTimer(t, f.clock)
	f.budget.configureOutputSilence(questionSilence)
	f.budget.providerStarted()
	awaitSilenceTimer(t, f.clock)
	engine.start(f.budget, f.inbox, nil)
	t.Cleanup(func() {
		// Most tests end before the turn does, which is an evidence fault.
		engine.endOutput(nil)
		if err := engine.Complete(); err != nil && !errors.Is(err, task.ErrEvidenceFault) {
			t.Error(err)
		}
		f.budget.complete(opts)
		runfixture.Require(t, f.budget.await())
	})
	f.provider("ready")
	return f
}

func (f *questionFixture) provider(line string) { f.engine.Observe([]byte(line + "\n")) }

func (f *questionFixture) reply(messageID, requestID string) {
	f.t.Helper()
	_, err := f.engine.td.SubmitInteraction(taskinteraction.InteractionMessage{
		ID: strings.Repeat(messageID, 32), Kind: "reply", RequestID: requestID, Answers: map[string][]string{"choice": {"Blue"}},
	})
	runfixture.Require(f.t, err)
	f.inbox.Tick(0)
}

// cancelTask records a person's stop request, which closes the inbox.
func (f *questionFixture) cancelTask() {
	f.t.Helper()
	permit, err := f.engine.td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	runfixture.Require(f.t, err)
	runfixture.Require(f.t, permit.Release())
	f.inbox.Tick(0)
}

func (f *questionFixture) requireDelivered(requestID string) {
	f.t.Helper()
	line, err := f.input.ReadString('\n')
	runfixture.Require(f.t, err)
	if line != "answer "+requestID+"\n" {
		f.t.Fatalf("delivered %q for %s", line, requestID)
	}
}

func (f *questionFixture) requirePaused() {
	f.t.Helper()
	select {
	case <-f.clock.stopped:
	case <-time.After(hanglimit.Duration):
		f.t.Fatal("an open question left the silence timer armed")
	}
}

// requireStillPaused follows an observed engine effect, so no timer can be late.
func (f *questionFixture) requireStillPaused() {
	f.t.Helper()
	select {
	case deadline := <-f.clock.created:
		f.t.Fatalf("silence timer armed for %s while a question was open", deadline)
	case stop := <-f.stopped:
		f.t.Fatalf("stopped while a question was open: %+v", stop)
	default:
	}
}

// requireFullWindow requires one full silence limit from now. The engine can
// notice that the provider stopped reading before it ends the wait for an
// answer. The limit of a blocked provider is then armed first, and the silence
// limit must still follow.
func (f *questionFixture) requireFullWindow() time.Time {
	f.t.Helper()
	deadline := awaitSilenceTimer(f.t, f.clock)
	if f.readingStopped && deadline.Equal(f.clock.Now().Add(documentedLimit)) {
		deadline = awaitSilenceTimer(f.t, f.clock)
	}
	if want := f.clock.Now().Add(questionSilence); !deadline.Equal(want) {
		f.t.Fatalf("silence deadline=%s, want one full limit at %s", deadline, want)
	}
	return deadline
}

func (f *questionFixture) requireStop(cause string, deadline time.Time) {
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

func TestQuestionLongerThanSilenceLimitIsStillAnswered(t *testing.T) {
	f := newQuestionFixture(t, nil)
	f.provider("ask q1")
	f.requirePaused()
	f.clock.advance(3 * questionSilence)
	f.reply("a", "q1")
	f.requireDelivered("q1")
	// The provider never confirms the answer; a hang must still be caught.
	deadline := f.requireFullWindow()
	f.clock.advance(questionSilence)
	f.requireStop(silencepolicy.StopCauseOutputSilence, deadline)
}

func TestSilenceRestartsOnlyAfterTheLastOpenQuestion(t *testing.T) {
	f := newQuestionFixture(t, nil)
	// One chunk opens both questions before the engine can take a reply.
	f.provider("ask q1\nask q2")
	f.requirePaused()
	f.reply("a", "q1")
	f.requireDelivered("q1")
	f.clock.advance(3 * questionSilence)
	f.requireStillPaused()
	// The provider may withdraw a question that nobody answered.
	f.provider("resolved q2")
	f.requireFullWindow()
}

func TestBudgetEndsWhileAQuestionIsOpen(t *testing.T) {
	f := newQuestionFixture(t, nil)
	wall := f.clock.Now().Add(time.Minute)
	f.provider("ask q1")
	f.requirePaused()
	f.clock.advance(time.Minute)
	f.requireStop("budget", wall)
}

func TestQuestionCannotReviveAnElapsedSilenceLimit(t *testing.T) {
	f := newQuestionFixture(t, nil)
	deadline := f.clock.Now().Add(questionSilence)
	// Move the clock without delivering the timer that is already due.
	f.clock.mu.Lock()
	f.clock.now = f.clock.now.Add(questionSilence)
	f.clock.mu.Unlock()
	f.provider("ask q1")
	f.requireStop(silencepolicy.StopCauseOutputSilence, deadline)
}

func (f *questionFixture) stopReading() {
	f.t.Helper()
	f.readingStopped = true
	stopReading(f.t, f.run)
	_, err := f.engine.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("b", 32), Kind: "steer", Text: "unread"})
	runfixture.Require(f.t, err)
	f.inbox.Tick(0)
}

func TestSilenceRestartsWhenAQuestionCanNoLongerBeAnswered(t *testing.T) {
	for _, tc := range []struct {
		name        string
		encodeFault error
		end         func(*questionFixture)
	}{
		{"reply refused by the adapter", errors.New("unsupported answer"), func(f *questionFixture) { f.reply("a", "q1") }},
		{"turn completed", nil, func(f *questionFixture) { f.provider("done") }},
		{"protocol failed", nil, func(f *questionFixture) { f.provider("malformed") }},
		{"task cancelled", nil, (*questionFixture).cancelTask},
		{"provider stopped reading", nil, (*questionFixture).stopReading},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuestionFixture(t, tc.encodeFault)
			f.provider("ask q1")
			f.requirePaused()
			f.clock.advance(3 * questionSilence)
			tc.end(f)
			deadline := f.requireFullWindow()
			f.clock.advance(questionSilence)
			f.requireStop(silencepolicy.StopCauseOutputSilence, deadline)
		})
	}
}
