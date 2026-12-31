package execution

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// echoedMachine reports each received line and is complete once the test has
// applied Done directly, so no process timing decides the outcome.
type echoedMachine struct{ lines chan string }

func (p *echoedMachine) Start([]byte) ([][]byte, error) { return nil, nil }
func (p *echoedMachine) Receive(line []byte) (transport.InteractionUpdate, error) {
	p.lines <- string(line)
	return transport.InteractionUpdate{}, nil
}
func (p *echoedMachine) Complete() error { return nil }

// protocolHangWatchdog only bounds a wait that a regression would leave stuck.
// It is not a latency requirement and never orders events.
const protocolHangWatchdog = hanglimit.Duration

// releaseFile closes f unless an earlier owner, such as the engine, already did.
func releaseFile(t *testing.T, f *os.File) error {
	t.Helper()
	if err := f.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

// testPipe returns a pipe whose ends are closed when the test ends, whatever
// its outcome. The engine may close the writer first.
func testPipe(t *testing.T) (reader, writer *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	runfixture.Require(t, err)
	t.Cleanup(func() {
		runfixture.Require(t, errors.Join(releaseFile(t, writer), releaseFile(t, reader)))
	})
	return reader, writer
}

// saturatedMachine queues a full outbound buffer, first frame included, and
// then applies Done before any writer exists. The returned bytes are exactly
// what a loss-free ordered close must deliver.
func saturatedMachine(t *testing.T, first []byte, input *os.File) (*interactiveInvocation, *echoedMachine, []byte) {
	t.Helper()
	protocol := &echoedMachine{lines: make(chan string, 1)}
	c := newInteractiveInvocation(nil, protocol, nil, input, nil)
	frames := [][]byte{first}
	for n := 1; n < outboundFrames; n++ {
		frames = append(frames, fmt.Appendf(nil, "frame-%d", n))
	}
	runfixture.Require(t, c.apply(transport.InteractionUpdate{Outbound: frames}))
	if err := c.apply(transport.InteractionUpdate{Outbound: [][]byte{[]byte("overflow")}}); err == nil {
		t.Fatal("queue saturation was not reported")
	}
	runfixture.Require(t, c.apply(transport.InteractionUpdate{Done: true}))
	var want []byte
	for _, frame := range frames {
		want = append(append(want, frame...), '\n')
	}
	return c, protocol, want
}

// machineRun owns one started engine, its budget and the native-input reader.
// join is the only release order: closing the reader first frees a writer
// blocked on a stalled pipe, so the engine and then the budget can be joined.
type machineRun struct {
	c      *interactiveInvocation
	budget *budgetOwner
	reader *os.File
	once   sync.Once
	err    error
}

func newMachineRun(c *interactiveInvocation, reader *os.File) *machineRun {
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	c.start(budget, expiry.RealClock{}, nil)
	return &machineRun{c: c, budget: budget, reader: reader}
}

func (m *machineRun) release(t *testing.T) {
	t.Helper()
	readerErr := releaseFile(t, m.reader)
	m.c.endOutput(nil)
	engineErr := m.c.Complete()
	m.budget.complete(Options{})
	m.err = errors.Join(readerErr, engineErr, m.budget.await())
}

// join releases the run once and returns the engine's completion result.
func (m *machineRun) join(t *testing.T) error {
	t.Helper()
	m.once.Do(func() { m.release(t) })
	return m.err
}

// startMachine registers the release at acquisition, so an assertion failure
// cannot leak the engine, budget or pipe. A release error is only a
// consequence of an earlier failure then, and is not reported again.
func startMachine(t *testing.T, c *interactiveInvocation, reader *os.File) *machineRun {
	t.Helper()
	m := newMachineRun(c, reader)
	t.Cleanup(func() {
		m.once.Do(func() {
			m.release(t)
			if m.err != nil && !t.Failed() {
				t.Errorf("machine release: %v", m.err)
			}
		})
	})
	return m
}

// drainMachine reads native stdin to EOF, which only the ordered close after
// the last queued frame can produce, and then joins the engine.
func drainMachine(t *testing.T, m *machineRun, want []byte) {
	t.Helper()
	runfixture.Require(t, m.reader.SetReadDeadline(time.Now().Add(protocolHangWatchdog)))
	got, err := io.ReadAll(m.reader)
	runfixture.Require(t, err)
	if !bytes.Equal(got, want) {
		t.Fatalf("Done discarded earlier frames: got %d bytes, want %d", len(got), len(want))
	}
	runfixture.Require(t, m.join(t))
}

func TestMachineDoneWithSaturatedQueueWritesEveryEarlierFrame(t *testing.T) {
	reader, writer := testPipe(t)
	c, _, want := saturatedMachine(t, []byte("frame-0"), writer)
	drainMachine(t, startMachine(t, c, reader), want)
}

func TestMachineDoneDoesNotBlockProtocolBehindBlockedWriter(t *testing.T) {
	reader, writer := testPipe(t)
	// No pipe buffer holds this frame, so the writer stays blocked until the
	// test reads; the protocol must keep consuming records meanwhile.
	c, protocol, want := saturatedMachine(t, bytes.Repeat([]byte("x"), 1<<20), writer)
	m := startMachine(t, c, reader)
	c.Observe([]byte("late\n"))
	select {
	case line := <-protocol.lines:
		if line != "late" {
			t.Fatalf("record after Done was not consumed: %q", line)
		}
	case <-time.After(protocolHangWatchdog):
		t.Fatal("protocol loop stalled behind the blocked writer")
	}
	drainMachine(t, m, want)
}

// A test that fails while the writer is blocked must still release it. This
// takes the cleanup path with no read, as an assertion failure would.
func TestMachineReleaseFreesBlockedWriterAndJoinsEngine(t *testing.T) {
	reader, writer := testPipe(t)
	c, _, _ := saturatedMachine(t, bytes.Repeat([]byte("x"), 1<<20), writer)
	m := newMachineRun(c, reader)
	joined := make(chan error, 1)
	go func() { joined <- m.join(t) }()
	select {
	case err := <-joined:
		if !errors.Is(err, brokenPipe(t)) {
			t.Fatalf("released writer did not fail on the closed reader: %v", err)
		}
	case <-time.After(protocolHangWatchdog):
		t.Fatal("release left the blocked writer or engine running")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("engine was not joined by release")
	}
}

// brokenPipe returns the platform's write-to-closed-reader errno, obtained from
// the OS so the tests need no platform constant.
func brokenPipe(t *testing.T) error {
	t.Helper()
	reader, writer := testPipe(t)
	runfixture.Require(t, releaseFile(t, reader))
	_, writeErr := writer.Write([]byte{0})
	var pathErr *os.PathError
	if !errors.As(writeErr, &pathErr) {
		t.Fatalf("write to a pipe without a reader did not fail: %v", writeErr)
	}
	return pathErr.Err
}

func TestMachineWriteFailureAfterDoneIsReported(t *testing.T) {
	reader, writer := testPipe(t)
	runfixture.Require(t, releaseFile(t, reader))
	c := newInteractiveInvocation(nil, &echoedMachine{lines: make(chan string, 1)}, nil, writer, nil)
	runfixture.Require(t, c.apply(transport.InteractionUpdate{Outbound: [][]byte{[]byte("reply")}}))
	runfixture.Require(t, c.apply(transport.InteractionUpdate{Done: true}))
	if err := startMachine(t, c, reader).join(t); !errors.Is(err, brokenPipe(t)) {
		t.Fatalf("native completion forgave a lost machine reply: %v", err)
	}
}
