package transport_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	childwire "github.com/hishamkaram/delegation-layer/internal/execution/testsupport/providerchild/wire"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const (
	protocolDiagnostic = "capture_error: native protocol did not complete: "
)

var (
	errFixtureIncomplete = errors.New("fixture protocol did not observe done")
	errFixtureMalformed  = errors.New("fixture protocol rejected a record")
	errFixtureBrief      = errors.New("fixture protocol received another brief")
)

// machineProtocolFixture has no Encode method: it is a machine Protocol only.
// It opts into record capture only when useRecord is set.
type machineProtocolFixture struct {
	brief       []byte
	onLine      func(string)
	useRecord   bool
	lines       []string
	recordCalls int
	done        bool
}

var _ transport.CurrentRecordInteractionProtocol = (*machineProtocolFixture)(nil)

func (p *machineProtocolFixture) Start(brief []byte) ([][]byte, error) {
	if !bytes.Equal(brief, p.brief) {
		return nil, errFixtureBrief
	}
	return [][]byte{[]byte("start")}, nil
}

func (p *machineProtocolFixture) Receive(line []byte) (transport.InteractionUpdate, error) {
	p.lines = append(p.lines, string(line))
	if p.onLine != nil {
		p.onLine(string(line))
	}
	switch string(line) {
	case "request":
		return transport.InteractionUpdate{Outbound: [][]byte{[]byte("response")}}, nil
	case "done":
		p.done = true
		return transport.InteractionUpdate{Done: true}, nil
	case "waiting", "late":
		return transport.InteractionUpdate{}, nil
	case "event":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready"}}, Outbound: [][]byte{[]byte("leak")}}, nil
	default:
		return transport.InteractionUpdate{}, errFixtureMalformed
	}
}

func (p *machineProtocolFixture) ReceiveRecord(v providerjson.Value) (transport.InteractionUpdate, error) {
	p.recordCalls++
	data, err := v.Raw(controlrecord.MaxControlRecordSize)
	if err != nil {
		return transport.InteractionUpdate{}, err
	}
	return p.Receive(data)
}

func (p *machineProtocolFixture) UseRecordCapture() bool { return p.useRecord }

func (p *machineProtocolFixture) Complete() error {
	if !p.done {
		return errFixtureIncomplete
	}
	return nil
}

type discardIdentityObserver struct{}

func (discardIdentityObserver) Observe([]byte)  {}
func (discardIdentityObserver) Complete() error { return nil }

type countingIdentityObserver struct{ observed, completed int }

func (o *countingIdentityObserver) Observe([]byte) { o.observed++ }
func (o *countingIdentityObserver) Complete() error {
	o.completed++
	return nil
}

func runMachineProtocol(t *testing.T, mode string, protocol *machineProtocolFixture, opts execution.Options) (*taskdir.TaskDir, *tracefixture.Log, outcome.Result) {
	t.Helper()
	td, permit, plan, brief := runfixture.Task(t, mode)
	protocol.brief = brief
	events := &tracefixture.Log{}
	opts.Protocol = protocol
	opts.Hooks.Event = events.Add
	opts.Hooks.Start = func(cmd *exec.Cmd) error {
		events.Add("start-hook")
		return cmd.Start()
	}
	return td, events, execution.Run(td, permit, plan, opts)
}

func assertSingleStart(t *testing.T, events *tracefixture.Log) {
	t.Helper()
	snapshot := events.Snapshot()
	hooks, started := 0, 0
	for _, name := range snapshot {
		if name == "start-hook" {
			hooks++
		}
		if name == "started" {
			started++
		}
	}
	if hooks != 1 || started != 1 {
		t.Fatalf("provider start was not exactly once: %v", snapshot)
	}
}

func assertNoInteractionJournal(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	for _, name := range []string{"interaction", ".interaction.lock"} {
		if _, err := os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("machine protocol touched the interaction journal %s: %v", name, err)
		}
	}
}

func rawStream(t *testing.T, td *taskdir.TaskDir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(td.Dir, "raw", name))
	runfixture.Require(t, err)
	return data
}

func assertProtocolRejected(t *testing.T, td *taskdir.TaskDir, r outcome.Result, cause error) {
	t.Helper()
	runfixture.Require(t, errors.Join(r.Error, r.CleanupError, r.StopError))
	if !errors.Is(r.ReceiptError, cause) {
		t.Fatalf("protocol fault was not reported: %v", r.ReceiptError)
	}
	if r.Outcome == nil || r.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("protocol fault was not sealed as a rejection: %+v", r.Outcome)
	}
	if got := string(runfixture.Payload(t, td, r.Outcome)); !strings.HasPrefix(got, protocolDiagnostic) {
		t.Fatalf("seal lost the protocol diagnostic: %q", got)
	}
	assertNoInteractionJournal(t, td)
}

func TestRunRejectsInvalidProtocolSelectionBeforeStart(t *testing.T) {
	for _, testCase := range []struct {
		name                            string
		interactive, protocol, interact bool
	}{
		{name: "interactive-without-protocol", interactive: true},
		{name: "interactive-with-machine-protocol", interactive: true, protocol: true},
		{name: "interactive-with-both", interactive: true, protocol: true, interact: true},
		{name: "ordinary-with-both", protocol: true, interact: true},
		{name: "ordinary-with-interaction", interact: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			td, permit, plan, _ := runfixture.WithPlan(t, "protocol-exchange", func(meta *taskmeta.MetaRecord, _ *execution.Plan) {
				meta.RequestedConfig.Interactive = testCase.interactive
			})
			events := &tracefixture.Log{}
			opts := execution.Options{Hooks: execution.Hooks{Event: events.Add}}
			if testCase.protocol {
				opts.Protocol = &machineProtocolFixture{}
			}
			if testCase.interact {
				opts.Interaction = &userfixture.Protocol{}
			}
			r := execution.Run(td, permit, plan, opts)
			if !errors.Is(r.Error, taskinteraction.ErrInteractionUnavailable) || r.Outcome != nil {
				t.Fatalf("invalid selection was not refused: %+v", r)
			}
			assertRefusedBeforeStart(t, td, events)
		})
	}
}

func TestRunRejectsIdentityObserverWithProtocol(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "protocol-exchange")
	events := &tracefixture.Log{}
	r := execution.Run(td, permit, plan, execution.Options{Protocol: &machineProtocolFixture{}, Identity: discardIdentityObserver{}, Hooks: execution.Hooks{Event: events.Add}})
	if !errors.Is(r.Error, transport.ErrProtocolIdentityObserver) || r.Outcome != nil {
		t.Fatalf("dropped identity observer was not refused: %+v", r)
	}
	assertRefusedBeforeStart(t, td, events)
}

func assertRefusedBeforeStart(t *testing.T, td *taskdir.TaskDir, events *tracefixture.Log) {
	t.Helper()
	if slices.Contains(events.Snapshot(), "start-entry") {
		t.Fatalf("refused selection reached launch preparation: %v", events.Snapshot())
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if inspection.StartedExists || inspection.SealExists || inspection.OutcomeExists {
		t.Fatalf("refused selection left launch evidence: %+v", inspection)
	}
	assertNoInteractionJournal(t, td)
}

func TestRunInteractiveSelectionSupersedesSuppliedIdentityObserver(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "protocol-interactive", func(meta *taskmeta.MetaRecord, _ *execution.Plan) {
		meta.RequestedConfig.Interactive = true
	})
	observer := &countingIdentityObserver{}
	runfixture.AssertSuccess(t, execution.Run(td, permit, plan, execution.Options{Interaction: &userfixture.Protocol{}, Identity: observer}))
	if observer.observed != 0 || observer.completed != 0 {
		t.Fatalf("historical interaction invoked the superseded observer: %+v", observer)
	}
	state, err := td.InteractionState()
	runfixture.Require(t, err)
	if !state.Closed {
		t.Fatalf("interactive journal was not closed and sealed: %+v", state)
	}
}

// The provider waits for the end of its input and Delegate waits for the provider,
// so the end of the output alone must end the conversation.
func TestAProviderThatEndsItsOutputBeforeItsTurnLosesItsInput(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "protocol-output-ends", func(meta *taskmeta.MetaRecord, _ *execution.Plan) {
		meta.RequestedConfig.Interactive = true
		meta.RequestedConfig.Budget = "1h0m0s"
	})
	done := make(chan outcome.Result, 1)
	go func() {
		done <- execution.Run(td, permit, plan, execution.Options{Interaction: &userfixture.Protocol{}})
	}()
	select {
	case result := <-done:
		if !errors.Is(result.ReceiptError, task.ErrEvidenceFault) {
			t.Fatalf("an unfinished turn was accepted: %+v", result)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("the provider and Delegate wait for each other")
	}
	if got := string(rawStream(t, td, "stderr")); got != "stdin-eof\n" {
		t.Fatalf("the provider did not end by itself: %q", got)
	}
}

func TestRunInteractiveSelectionKeepsUserJournal(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "protocol-interactive", func(meta *taskmeta.MetaRecord, _ *execution.Plan) {
		meta.RequestedConfig.Interactive = true
	})
	runfixture.AssertSuccess(t, execution.Run(td, permit, plan, execution.Options{Interaction: &userfixture.Protocol{}}))
	state, err := td.InteractionState()
	runfixture.Require(t, err)
	if !state.Closed {
		t.Fatalf("interactive journal was not closed and sealed: %+v", state)
	}
}

func TestMachineProtocolExchangeSealsWithoutInteractionJournal(t *testing.T) {
	for _, useRecord := range []bool{false, true} {
		t.Run(fmt.Sprintf("record-capture=%t", useRecord), func(t *testing.T) {
			protocol := &machineProtocolFixture{useRecord: useRecord}
			td, events, r := runMachineProtocol(t, "protocol-exchange", protocol, execution.Options{})
			runfixture.AssertSuccess(t, r)
			if got := string(runfixture.Payload(t, td, r.Outcome)); got != "request\ndone\nlate\n" {
				t.Fatalf("raw protocol output changed: %q", got)
			}
			// The record after Done is still parsed and validated.
			if !slices.Equal(protocol.lines, []string{"request", "done", "late"}) {
				t.Fatalf("protocol records were not all received: %q", protocol.lines)
			}
			wantRecordCalls := 0
			if useRecord {
				wantRecordCalls = len(protocol.lines)
			}
			if protocol.recordCalls != wantRecordCalls {
				t.Fatalf("record capture opt-in changed: calls=%d", protocol.recordCalls)
			}
			if got := string(rawStream(t, td, "stderr")); got != "stdin-eof\n" {
				t.Fatalf("Done did not end native input after the response: %q", got)
			}
			assertSingleStart(t, events)
			assertNoInteractionJournal(t, td)
		})
	}
}

func TestMachineProtocolIncompleteEOFSealsCompletionDiagnostic(t *testing.T) {
	td, events, r := runMachineProtocol(t, "protocol-incomplete", &machineProtocolFixture{}, execution.Options{})
	assertProtocolRejected(t, td, r, errFixtureIncomplete)
	if got := string(rawStream(t, td, "stdout")); got != "request\n" {
		t.Fatalf("raw evidence changed: %q", got)
	}
	assertSingleStart(t, events)
}

func TestMachineProtocolDeadlineClosesInputOnceWithoutRelaunch(t *testing.T) {
	clock := clockfixture.NewManual()
	stops := &tracefixture.Log{}
	protocol := &machineProtocolFixture{onLine: func(line string) {
		if line == "waiting" {
			clock.Tick(time.Minute)
		}
	}}
	opts := execution.Options{Clock: clock, Stopper: stopfixture.Observe(func(context.Context, time.Time) error {
		stops.Add("stop")
		return nil
	})}
	td, events, r := runMachineProtocol(t, "protocol-wait", protocol, opts)
	assertProtocolRejected(t, td, r, errFixtureIncomplete)
	if errors.Is(r.ReceiptError, os.ErrClosed) {
		t.Fatalf("native input was closed more than once: %v", r.ReceiptError)
	}
	if got := string(rawStream(t, td, "stderr")); got != "stdin-eof\n" {
		t.Fatalf("deadline did not close native input: %q", got)
	}
	tracefixture.Index(t, events.Snapshot(), "deadline-observed")
	assertSingleStart(t, events)
	if len(stops.Snapshot()) != 1 {
		t.Fatalf("budget stop was not requested exactly once: %v", stops.Snapshot())
	}
}

func TestMachineProtocolFaultDrainsRawCapture(t *testing.T) {
	td, events, r := runMachineProtocol(t, "protocol-flood", &machineProtocolFixture{}, execution.Options{})
	assertProtocolRejected(t, td, r, errFixtureMalformed)
	stdout := rawStream(t, td, "stdout")
	if len(stdout) != len("malformed\n")+len(childwire.FloodLine)*childwire.FloodLines {
		t.Fatalf("raw capture stopped after the protocol fault: %d bytes", len(stdout))
	}
	if got := string(rawStream(t, td, "stderr")); got != "stdin-eof\n" {
		t.Fatalf("protocol fault wrote native input: %q", got)
	}
	assertSingleStart(t, events)
}

func TestMachineProtocolEventsRejectBeforeOutbound(t *testing.T) {
	for _, testCase := range []struct {
		mode  string
		cause error
	}{
		{mode: "protocol-event", cause: transport.ErrMachineProtocolEvents},
		{mode: "protocol-done-event", cause: transport.ErrMachineProtocolEvents},
		{mode: "protocol-done-request", cause: taskinteraction.ErrInteractionClosed},
	} {
		t.Run(testCase.mode, func(t *testing.T) {
			td, events, r := runMachineProtocol(t, testCase.mode, &machineProtocolFixture{}, execution.Options{})
			assertProtocolRejected(t, td, r, testCase.cause)
			if got := string(rawStream(t, td, "stderr")); got != "stdin-eof\n" {
				t.Fatalf("rejected update reached native input: %q", got)
			}
			assertSingleStart(t, events)
		})
	}
}
