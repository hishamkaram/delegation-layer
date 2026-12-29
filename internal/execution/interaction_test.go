package execution

import (
	"bufio"
	"bytes"
	"errors"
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
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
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
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	c.start(budget, expiry.RealClock{}, nil)
	c.Observe([]byte("malformed\n"))
	<-c.protocolDone
	// Observe after failure must not retain data or strand the stdout capturer.
	c.Observe([]byte(strings.Repeat("x", controlrecord.MaxControlRecordSize)))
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

func TestInteractionBudgetClosesInputWithoutAnotherLaunch(t *testing.T) {
	invocation, c := preparedInteraction(t)
	clock := clockfixture.NewManual()
	budget, _ := armBudget(clock, time.Minute, Options{})
	c.start(budget, expiry.RealClock{}, nil)
	clock.Tick(time.Minute)
	<-budget.workContext.Done()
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
	runfixture.Require(t, c.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
}

// Expected input closure after native completion leaves only user delivery
// unknown. The same state on a machine transport is a lost protocol reply.
func TestCompletionForgivesClosedInputOnlyForUserDelivery(t *testing.T) {
	for _, closed := range []error{os.ErrClosed, io.ErrClosedPipe, brokenPipe(t)} {
		protocol := &userfixture.Protocol{Done: true}
		user := &interactiveInvocation{protocol: protocol, user: protocol, finished: true, writeFault: closed}
		if err := user.completionError(); err != nil {
			t.Fatalf("historical user closure %v became a fault: %v", closed, err)
		}
		machine := &interactiveInvocation{protocol: protocol, finished: true, writeFault: closed}
		if err := machine.completionError(); !errors.Is(err, closed) {
			t.Fatalf("machine write failure %v was forgiven: %v", closed, err)
		}
	}
}
