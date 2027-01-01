package execution

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type recordCaptureFixtureProtocol struct {
	useRecord    bool
	recordCalls  int
	receiveCalls int
}

func (p *recordCaptureFixtureProtocol) Start([]byte) ([][]byte, error) { return nil, nil }
func (p *recordCaptureFixtureProtocol) Receive([]byte) (transport.InteractionUpdate, error) {
	p.receiveCalls++
	return transport.InteractionUpdate{}, nil
}

func (p *recordCaptureFixtureProtocol) ReceiveRecord(providerjson.Value) (transport.InteractionUpdate, error) {
	p.recordCalls++
	return transport.InteractionUpdate{}, nil
}
func (p *recordCaptureFixtureProtocol) UseRecordCapture() bool { return p.useRecord }
func (p *recordCaptureFixtureProtocol) Encode(taskinteraction.InteractionMessage) ([]byte, error) {
	return nil, nil
}
func (p *recordCaptureFixtureProtocol) Complete() error { return nil }

func TestConsumeRecordUsesCurrentCaptureOnlyWhenProtocolOptsIn(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		useRecord bool
		records   int
		receives  int
	}{
		{name: "historical", useRecord: false, records: 0, receives: 1},
		{name: "current", useRecord: true, records: 1, receives: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			protocol := &recordCaptureFixtureProtocol{useRecord: testCase.useRecord}
			invocation := &interactiveInvocation{protocol: protocol}
			data := []byte(`{"type":"event"}`)
			if err := invocation.consumeRecord(providerjson.Value{Reader: bytes.NewReader(data), End: int64(len(data))}); err != nil {
				t.Fatal(err)
			}
			if protocol.recordCalls != testCase.records || protocol.receiveCalls != testCase.receives {
				t.Fatalf("record calls=%d receive calls=%d", protocol.recordCalls, protocol.receiveCalls)
			}
		})
	}
}

func preparedInteraction(t *testing.T, faults ...taskdir.FaultInjector) (*invocation, *interactiveInvocation) {
	t.Helper()
	td, permit, _, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, _ *Plan) {
		meta.RequestedConfig.Interactive = true
		// A stop request can only be recorded against a complete supervisor reference.
		meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
		meta.SupervisorConfig.ClientSHA256 = meta.SupervisorConfig.ConfigDigest
		meta.SupervisorConfig.ResolvedConfigSHA256 = meta.SupervisorConfig.ConfigDigest
	}, faults...)
	runfixture.Require(t, permit.Consume())
	t.Cleanup(func() { runfixture.Require(t, permit.Release()) })
	runfixture.Require(t, td.RecordStarted(0))
	invocation, err := prepareInvocation(td)
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, invocation.discard()) })
	protocol := &userfixture.Protocol{}
	_, err = invocation.prepareInteraction(protocol, protocol)
	runfixture.Require(t, err)
	return invocation, invocation.interaction
}

func TestInteractionDeliveryAndNaturalInputClosure(t *testing.T) {
	invocation, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "literal $HOME guidance"}
	_, err := c.td.SubmitInteraction(message)
	runfixture.Require(t, err)
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	clock := clockfixture.NewManual()
	c.start(budget, clock, nil)
	clock.Tick(0)
	line, err := bufio.NewReader(invocation.stdin).ReadString('\n')
	runfixture.Require(t, err)
	if line != message.Text+"\n" {
		t.Fatalf("native message changed: %q", line)
	}
	c.Observe([]byte("done\n"))
	c.endOutput(nil)
	runfixture.Require(t, c.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
	extra, err := io.ReadAll(invocation.stdin)
	runfixture.Require(t, err)
	if len(extra) != 0 {
		t.Fatalf("unexpected extra native input: %q", extra)
	}
	next, err := c.td.NextInteraction()
	runfixture.Require(t, err)
	if next != nil {
		t.Fatal("delivered message became eligible for replay")
	}
	runfixture.Require(t, c.td.SealInteraction())
}

// The runner, not an adapter, declares which journal fields it can read.
func TestRunnerDeclaresItsJournalVersionWhenReady(t *testing.T) {
	_, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	state, err := c.td.InteractionState()
	runfixture.Require(t, err)
	if state.Capabilities.Version != taskinteraction.CurrentVersion {
		t.Fatalf("ready declared version %d", state.Capabilities.Version)
	}
}

func TestInteractionProtocolFailureClosesInputAndDrainsFurtherCapture(t *testing.T) {
	invocation, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	c.start(budget, expiry.RealClock{}, nil)
	c.Observe([]byte("malformed\n"))
	<-c.protocolDone
	// The provider can run on, but nobody reads messages any more.
	requireClosedToOthers(t, c.td)
	// Observe after failure must not retain data or strand the stdout capturer.
	c.Observe([]byte(strings.Repeat("x", controlrecord.MaxControlRecordSize)))
	c.endOutput(nil)
	if err := c.Complete(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("protocol fault hidden: %v", err)
	}
	// Provider interpreters match this exact text to explain a setup refusal.
	if got, want := c.completionDiagnostic(), transport.InteractionFault(errors.Join(task.ErrEvidenceFault, task.ErrEvidenceFault)); got != want {
		t.Fatalf("sealed error=%q, want the refusal then the incomplete turn %q", got, want)
	}
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
	data, err := io.ReadAll(invocation.stdin)
	runfixture.Require(t, err)
	if len(data) != 0 {
		t.Fatal("protocol failure sent unexpected bytes")
	}
}

func requireClosedToOthers(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	store, err := taskdir.OpenStore(filepath.Dir(filepath.Dir(td.Dir)))
	runfixture.Require(t, err)
	defer func() { runfixture.Require(t, store.Close()) }()
	observer, err := store.OpenTask(td.TaskID)
	runfixture.Require(t, err)
	defer func() { runfixture.Require(t, observer.Close()) }()
	receipt, err := observer.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("c", 32), Kind: "steer", Text: "late"})
	if !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("accepted after the runner stopped reading: %+v, %v", receipt, err)
	}
}

func awaitClosedToOthers(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	inbox, err := os.OpenFile(filepath.Join(td.Dir, ".inbox.lock"), os.O_RDWR, 0)
	runfixture.Require(t, err)
	defer func() { runfixture.Require(t, inbox.Close()) }()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	for unix.Flock(int(inbox.Fd()), unix.LOCK_SH|unix.LOCK_NB) != nil {
		if ctx.Err() != nil {
			t.Fatal("the inbox stayed open")
		}
		time.Sleep(time.Millisecond)
	}
	requireClosedToOthers(t, td)
}

// The runner knows about every message that never reached the writer.
func TestMessagesTheWriterNeverTookAreRejected(t *testing.T) {
	for name, writerEnds := range map[string]func(c *interactiveInvocation, take func()){
		"after it was queued":  func(c *interactiveInvocation, take func()) { take(); close(c.writerDone) },
		"while it is reserved": func(c *interactiveInvocation, take func()) { close(c.writerDone); take() },
	} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
			runfixture.Require(t, c.consume([]byte("ready\n")))
			_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "unread"})
			runfixture.Require(t, err)
			writerEnds(c, func() { runfixture.Require(t, c.deliver()) })
			runfixture.Require(t, c.writerEnded())
			c.budget.complete(Options{})
			runfixture.Require(t, c.budget.await())
			state, err := c.td.InteractionState()
			runfixture.Require(t, err)
			if len(state.Deliveries) != 1 || state.Deliveries[0].State != "rejected" {
				t.Fatalf("a message that was never written: %+v", state.Deliveries)
			}
			requireClosedToOthers(t, c.td)
		})
	}
}

// Others already see a waiting message as rejected. Taking it now would turn
// that final answer into an uncertain one.
func TestAClosedInboxIsNotReadAgain(t *testing.T) {
	_, c := preparedInteraction(t)
	c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
	runfixture.Require(t, c.consume([]byte("ready\n")))
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "waiting"})
	runfixture.Require(t, err)
	before, err := c.td.InteractionState()
	runfixture.Require(t, err)
	close(c.writerDone)
	runfixture.Require(t, c.writerEnded())
	runfixture.Require(t, c.pollInbox())
	after, err := c.td.InteractionState()
	runfixture.Require(t, err)
	if after.Cursor != before.Cursor {
		t.Fatalf("the runner took a message it cannot deliver: %+v", after)
	}
	c.budget.complete(Options{})
	runfixture.Require(t, c.budget.await())
}

func TestAWriterThatEndsAfterTheTurnChangesNothing(t *testing.T) {
	_, c := preparedInteraction(t)
	c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
	runfixture.Require(t, c.consume([]byte("ready\n")))
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "late"})
	runfixture.Require(t, err)
	runfixture.Require(t, c.deliver())
	runfixture.Require(t, c.consume([]byte("done\n")))
	close(c.writerDone)
	runfixture.Require(t, c.writerEnded())
	c.budget.complete(Options{})
	runfixture.Require(t, c.budget.await())
}

// A provider can take minutes to exit after its last turn. Others must not wait
// for that to see that the interaction is over.
func TestAFinishedTurnClosesTheJournalBeforeTheProviderExits(t *testing.T) {
	_, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\ndone\n")))
	close(c.writerDone)
	runfixture.Require(t, c.writerEnded())
	state, err := c.td.JournaledInteraction()
	runfixture.Require(t, err)
	if !state.Closed {
		t.Fatal("the journal stayed open while the provider was still exiting")
	}
}

// The provider can end its turn before the writer reports the answer it took.
func TestAWrittenAnswerEndsItsQuestionEvenAfterTheTurn(t *testing.T) {
	for name, turnEndsFirst := range map[string]bool{"receipt first": false, "turn first": true} {
		t.Run(name, func(t *testing.T) {
			_, c := preparedInteraction(t)
			protocol := &userfixture.Unconfirmed{}
			c.protocol, c.user = protocol, protocol
			c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
			runfixture.Require(t, c.consume([]byte("ready\nask answered\nask open\n")))
			id := strings.Repeat("a", 32)
			_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "answered", Answers: map[string][]string{"choice": {"yes"}}})
			runfixture.Require(t, err)
			runfixture.Require(t, c.deliver())
			if frame := <-c.outbound; frame.messageID != id {
				t.Fatalf("queued frame of %q", frame.messageID)
			}
			if turnEndsFirst {
				runfixture.Require(t, c.consume([]byte("done\n")))
			}
			c.written <- id
			if !turnEndsFirst {
				runfixture.Require(t, c.recordSent(<-c.written))
				runfixture.Require(t, c.consume([]byte("done\n")))
			}
			close(c.writerDone)
			runfixture.Require(t, c.settle())
			state, err := c.td.InteractionState()
			runfixture.Require(t, err)
			if !state.Closed || len(state.UnansweredRequests) != 1 || state.UnansweredRequests[0].ID != "open" || state.Deliveries[0].State != "sent" {
				t.Fatalf("ended state: %+v", state)
			}
			c.budget.complete(Options{})
			runfixture.Require(t, c.budget.await())
		})
	}
}

// A stop or a deadline ends the interaction for others before the writer
// reports. What the provider already read must not be recorded as unknown.
func TestAReceiptAfterAStopIsStillSaved(t *testing.T) {
	_, c := preparedInteraction(t)
	protocol := &userfixture.Unconfirmed{}
	c.protocol, c.user = protocol, protocol
	c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
	runfixture.Require(t, c.consume([]byte("ready\nask q1\n")))
	id := strings.Repeat("a", 32)
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "q1", Answers: map[string][]string{"choice": {"yes"}}})
	runfixture.Require(t, err)
	runfixture.Require(t, c.deliver())
	stop, err := c.td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	runfixture.Require(t, err)
	runfixture.Require(t, stop.Release())
	runfixture.Require(t, c.recordSent(id))
	state, err := c.td.InteractionState()
	runfixture.Require(t, err)
	if !state.Closed || len(state.UnansweredRequests) != 0 || len(state.Deliveries) != 1 || state.Deliveries[0].State != "sent" {
		t.Fatalf("state after the stop: %+v", state)
	}
	// Once the journal itself is closed, a receipt changes nothing.
	runfixture.Require(t, c.consume([]byte("done\n")))
	close(c.writerDone)
	runfixture.Require(t, c.settle())
	cursor := state.Cursor
	runfixture.Require(t, c.recordSent(id))
	state, err = c.td.InteractionState()
	runfixture.Require(t, err)
	if state.Cursor != cursor+1 {
		t.Fatalf("cursor %d, want only the closed event after %d", state.Cursor, cursor)
	}
	c.budget.complete(Options{})
	runfixture.Require(t, c.budget.await())
}

// Whoever sees the inbox closed must also see every message the writer sent.
func TestTheInboxClosesAfterTheWritersReceipts(t *testing.T) {
	fault := &inboxCloseObserver{}
	_, c := preparedInteraction(t, fault)
	c.budget, _ = armBudget(expiry.RealClock{}, time.Minute, Options{})
	runfixture.Require(t, c.consume([]byte("ready\n")))
	id := strings.Repeat("a", 32)
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "read"})
	runfixture.Require(t, err)
	runfixture.Require(t, c.deliver())
	<-c.outbound
	c.written <- id
	close(c.writerDone)
	fault.observe = func() {
		state, stateErr := c.td.JournaledInteraction()
		runfixture.Require(t, stateErr)
		fault.states = append(fault.states, state.Deliveries[0].State)
	}
	runfixture.Require(t, c.writerEnded())
	fault.observe = nil
	if len(fault.states) == 0 || fault.states[0] != "sent" {
		t.Fatalf("delivery when the inbox closed: %v", fault.states)
	}
	c.budget.complete(Options{})
	runfixture.Require(t, c.budget.await())
}

// A finished turn closes its journal before others see the inbox closed.
func TestTheInboxClosesAfterTheEndOfTheTurnIsSaved(t *testing.T) {
	fault := &inboxCloseObserver{}
	_, c := preparedInteraction(t, fault)
	runfixture.Require(t, c.consume([]byte("ready\nask q1\n")))
	closed := make(chan bool, 1)
	fault.observe = func() {
		state, err := c.td.JournaledInteraction()
		closed <- err == nil && state.Closed && len(state.UnansweredRequests) == 1
	}
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	c.start(budget, clockfixture.NewManual(), nil)
	c.Observe([]byte("done\n"))
	c.endOutput(nil)
	runfixture.Require(t, c.Complete())
	if !<-closed {
		t.Fatal("the inbox closed before the turn's end was saved")
	}
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
}

// inboxCloseObserver looks at the task at the moment its inbox lock is released.
type inboxCloseObserver struct {
	faultfixture.BaseFaultInjector
	observe func()
	states  []string
}

func (*inboxCloseObserver) OnLockFileBarrier(string) error      { return nil }
func (*inboxCloseObserver) OnLockParentDirBarrier(string) error { return nil }
func (o *inboxCloseObserver) OnFlock(path string, operation int) error {
	if o.observe != nil && filepath.Base(path) == ".inbox.lock" && operation&unix.LOCK_UN != 0 {
		o.observe()
	}
	return nil
}

func stopReading(t *testing.T, invocation *invocation) {
	t.Helper()
	runfixture.Require(t, invocation.stdin.Close())
	var err error
	invocation.stdin, err = os.Open(os.DevNull)
	runfixture.Require(t, err)
}

// A lost message must not decide by chance whether a finished turn succeeds. A
// machine protocol cannot go on without its reply.
func TestAFrameAfterTheWriterEndedAlwaysHasTheSameResult(t *testing.T) {
	_, c := preparedInteraction(t)
	close(c.writerDone)
	for range 50 {
		if err := c.queue(interactionFrame{data: []byte("answer")}); err != nil {
			t.Fatalf("a lost frame failed the turn: %v", err)
		}
	}
	c.user = nil
	for range 50 {
		if err := c.queue(interactionFrame{data: []byte("answer")}); err == nil {
			t.Fatal("a lost machine reply was hidden")
		}
	}
}

func TestAQuestionNobodyCanAnswerCallsNobody(t *testing.T) {
	_, c := preparedInteraction(t)
	alerts := recordingAlerts{td: c.td, events: &tracefixture.Log{}, asked: make(chan askedAlert, 1)}
	c.alerts = alerts
	runfixture.Require(t, c.consume([]byte("ready\n")))
	close(c.writerDone)
	runfixture.Require(t, c.consume([]byte("ask q1\n")))
	state, err := c.td.InteractionState()
	runfixture.Require(t, err)
	if len(alerts.asked) != 0 || len(c.awaiting) != 0 || len(state.PendingRequests) != 1 {
		t.Fatalf("%d alerts, awaiting %v, state %+v", len(alerts.asked), c.awaiting, state)
	}
}

// A provider can stop reading its input and still finish its turn.
func TestAProviderThatStopsReadingGetsNoMoreMessages(t *testing.T) {
	invocation, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	stopReading(t, invocation)
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "unread"})
	runfixture.Require(t, err)
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	clock := clockfixture.NewManual()
	c.start(budget, clock, nil)
	clock.Tick(0)
	<-c.writerDone
	// No further look at the inbox is needed to close it.
	awaitClosedToOthers(t, c.td)
	c.Observe([]byte("done\n"))
	c.endOutput(nil)
	runfixture.Require(t, c.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
}

func TestInteractionBudgetClosesInputWithoutAnotherLaunch(t *testing.T) {
	invocation, c := preparedInteraction(t)
	clock := clockfixture.NewManual()
	budget, _ := armBudget(clock, time.Minute, Options{})
	c.start(budget, expiry.RealClock{}, nil)
	clock.Tick(time.Minute)
	<-budget.workContext.Done()
	c.endOutput(nil)
	if err := c.Complete(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unfinished turn became successful: %v", err)
	}
	budget.complete(Options{})
	if err := budget.await(); err == nil {
		t.Fatal("missing supervisor stop capability hidden")
	}
	data, err := io.ReadAll(invocation.stdin)
	runfixture.Require(t, err)
	if len(data) != 0 {
		t.Fatal("budget expiry wrote native input")
	}
}

func TestInteractionCompletionPreservesUncertainConcurrentDelivery(t *testing.T) {
	_, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	id := strings.Repeat("b", 32)
	_, err := c.td.SubmitInteraction(taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "late guidance"})
	runfixture.Require(t, err)
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	c.budget = budget
	// Hold the writer until after native completion closes input. This ordering
	// also covers a write already blocked when completion arrives.
	runfixture.Require(t, c.deliver())
	runfixture.Require(t, c.consume([]byte("done\n")))
	c.start(budget, expiry.RealClock{}, nil)
	c.endOutput(nil)
	runfixture.Require(t, c.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
	state, err := c.td.InteractionState()
	runfixture.Require(t, err)
	if !state.Closed || len(state.Deliveries) != 1 || state.Deliveries[0].State != "unknown" {
		t.Fatalf("concurrent delivery gained false certainty: %+v", state)
	}
	message, err := c.td.NextInteraction()
	runfixture.Require(t, err)
	if message != nil {
		t.Fatal("uncertain delivery became eligible for replay")
	}
	// An unrelated writer fault must remain fatal, even after native success.
	c.writeFault = io.ErrShortWrite
	if !errors.Is(c.completionError(), io.ErrShortWrite) {
		t.Fatal("unrelated writer failure hidden")
	}
}

type interactionUnlockFault struct {
	faultfixture.BaseFaultInjector
	armed bool
}

func (*interactionUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (*interactionUnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *interactionUnlockFault) OnFlock(path string, operation int) error {
	if f.armed && filepath.Base(path) == ".interaction.lock" && operation&unix.LOCK_UN != 0 {
		return unix.EIO
	}
	return nil
}

// A fault of Delegate's own record that ends a conversation is sealed as such,
// so nobody blames the provider for it. What the provider broke stays its own,
// such as a question that no interaction can hold. A question that only finds
// this interaction too full is Delegate's limit.
func TestARecordFaultIsSealedAsDelegatesOwn(t *testing.T) {
	const own = "interactive protocol did not complete: delegate could not use its interaction record: "
	for line, test := range map[string]struct {
		breakLock, breakJournal, own bool
	}{
		"ask q1\n":                   {breakLock: true, own: true},
		"ask q2\n":                   {breakJournal: true, own: true},
		"ask q3\nask q3\n":           {},
		"malformed\n":                {},
		"size 300000\n":              {},
		"size 600000\n":              {},
		"size 150000\nsize 150001\n": {own: true},
	} {
		want := test.own
		fault := &interactionUnlockFault{}
		_, c := preparedInteraction(t, fault)
		runfixture.Require(t, c.consume([]byte("ready\n")))
		fault.armed = test.breakLock
		if test.breakJournal {
			repeatSavedEvent(t, c.td)
		}
		budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
		c.start(budget, expiry.RealClock{}, nil)
		c.Observe([]byte(line))
		c.endOutput(nil)
		if err := c.Complete(); err == nil || errors.Is(err, unix.EIO) != test.breakLock {
			t.Fatalf("%q: %v", line, err)
		}
		sealed := c.completionDiagnostic()
		if _, diagnosed := transport.RecordFaultDiagnostic(sealed); diagnosed != want || strings.HasPrefix(sealed, own) != want {
			t.Fatalf("%q sealed %q", line, sealed)
		}
		budget.complete(Options{})
		runfixture.Require(t, budget.await())
	}
}

// repeatSavedEvent damages the journal with an event that no writer could have
// saved: reading it conflicts with the event before it.
func repeatSavedEvent(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	path := func(sequence int) string {
		return filepath.Join(td.Dir, "interaction", fmt.Sprintf("%020d.json", sequence))
	}
	first, err := os.ReadFile(path(1))
	runfixture.Require(t, err)
	runfixture.Require(t, os.WriteFile(path(2), bytes.Replace(first, []byte(`"sequence":1`), []byte(`"sequence":2`), 1), 0o600))
}

func TestEndedInteractionDoesNotHideALockFault(t *testing.T) {
	for _, faulty := range []bool{false, true} {
		fault := &interactionUnlockFault{}
		_, c := preparedInteraction(t, fault)
		runfixture.Require(t, c.consume([]byte("ready\n")))
		stop, err := c.td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
		runfixture.Require(t, err)
		runfixture.Require(t, stop.Release())
		fault.armed = faulty
		if err = c.deliver(); errors.Is(err, unix.EIO) != faulty || c.finished == faulty {
			t.Fatalf("lock fault %v: finished=%v err=%v", faulty, c.finished, err)
		}
	}
}

// A label sent as the answer could be read by a provider as "skipped".
func TestChosenValueReachesTheProviderUnchanged(t *testing.T) {
	invocation, c := preparedInteraction(t)
	runfixture.Require(t, c.consume([]byte("ready\n")))
	runfixture.Require(t, c.consume([]byte("offer question\n")))
	reply := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", RequestID: "question", Answers: map[string][]string{"mode": {"Fast mode"}}}
	if _, err := c.td.SubmitInteraction(reply); !errors.Is(err, choice.ErrLabel) {
		t.Fatalf("label accepted as an answer: %v", err)
	}
	reply.Answers = map[string][]string{"mode": {"opt-7"}}
	_, err := c.td.SubmitInteraction(reply)
	runfixture.Require(t, err)
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	clock := clockfixture.NewManual()
	c.start(budget, clock, nil)
	clock.Tick(0)
	line, err := bufio.NewReader(invocation.stdin).ReadString('\n')
	runfixture.Require(t, err)
	if line != "answer question opt-7\n" {
		t.Fatalf("provider received %q", line)
	}
	c.Observe([]byte("done\n"))
	c.endOutput(nil)
	runfixture.Require(t, c.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
}

// Expected input closure after native completion leaves only user delivery
// unknown, also when the provider ended by itself before the last frame. The
// same state on a machine transport is a lost protocol reply.
func TestCompletionForgivesClosedInputOnlyForUserDelivery(t *testing.T) {
	for _, closed := range []error{os.ErrClosed, io.ErrClosedPipe, brokenPipe(t)} {
		protocol := &userfixture.Protocol{Done: true}
		for _, finished := range []bool{true, false} {
			user := &interactiveInvocation{protocol: protocol, user: protocol, finished: finished, writeFault: closed}
			if err := user.completionError(); err != nil {
				t.Fatalf("user closure %v with finished=%t became a fault: %v", closed, finished, err)
			}
		}
		incomplete := &userfixture.Protocol{}
		if err := (&interactiveInvocation{protocol: incomplete, user: incomplete, writeFault: closed}).completionError(); !errors.Is(err, closed) {
			t.Fatalf("closure %v before native completion was forgiven: %v", closed, err)
		}
		machine := &interactiveInvocation{protocol: protocol, finished: true, writeFault: closed}
		if err := machine.completionError(); !errors.Is(err, closed) {
			t.Fatalf("machine write failure %v was forgiven: %v", closed, err)
		}
	}
}
