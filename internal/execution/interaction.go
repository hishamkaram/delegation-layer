package execution

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const (
	interactionPollInterval = 250 * time.Millisecond
	// outboundFrames bounds frames queued for the sole stdin writer.
	outboundFrames = 16
	// unreachable is the reason of a message that the runner could not write.
	unreachable = "the provider no longer reads messages"
)

var errOutputLost = errors.New("the provider's output could not be saved")

type interactionFrame struct {
	data      []byte
	messageID string
}

// interactiveInvocation is the single protocol engine on the core transport.
// Its user channel is nil for a machine protocol, which never touches the
// interaction journal.
type interactiveInvocation struct {
	td           *taskdir.TaskDir
	protocol     transport.Protocol
	user         transport.InteractionProtocol
	input        *os.File
	brief        []byte
	chunks       chan []byte
	records      chan providerjson.Value
	outbound     chan interactionFrame
	written      chan string
	outputLost   chan struct{}
	protocolDone chan struct{}
	writerDone   chan struct{}
	closerDone   chan struct{}
	done         chan struct{}
	budget       *budgetOwner
	clock        expiry.Clock
	alerts       QuestionAlerts
	pending      []byte
	// awaiting holds the questions a person can still answer. Only the engine
	// goroutine uses it; the budget owner derives its silence pause from it.
	awaiting map[string]struct{}
	finished bool
	// closing means the native turn ended and the journal still has to say so.
	closing bool
	// failed is true once the conversation can publish no result any more.
	failed bool
	// stopped is true once the engine found a saved stop. A turn that completes
	// first can still publish its result.
	stopped bool
	// asked is true while a question that nobody can answer may hold the provider.
	asked       bool
	fault       error
	writeFault  error
	closeFault  error
	settleFault error
	closeOnce   sync.Once
	// inputClosed is set before the provider can see the end of its input.
	inputClosed atomic.Bool
	// The runner lease owns mismatch latching; this callback only borrows it.
	validateProject func(context.Context) error
	// outboundOnce closes the frame queue: at machine Done, or when the engine ends.
	outboundOnce sync.Once
}

func (i *invocation) prepareInteraction(protocol transport.Protocol, user transport.InteractionProtocol) (transport.IdentityObserver, error) {
	if protocol == nil {
		return nil, nil
	}
	brief, err := io.ReadAll(io.LimitReader(i.stdin, task.MaxBriefSize+1))
	if err != nil {
		return nil, err
	}
	if len(brief) > task.MaxBriefSize {
		return nil, controlrecord.ErrControlRecordTooBig
	}
	if user != nil {
		if err = i.td.BeginInteraction(); err != nil {
			return nil, err
		}
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	if err = i.stdin.Close(); err != nil {
		return nil, errors.Join(err, reader.Close(), writer.Close())
	}
	i.stdin = reader
	i.interaction = newInteractiveInvocation(i.td, protocol, user, writer, brief)
	return i.interaction, nil
}

func newInteractiveInvocation(td *taskdir.TaskDir, protocol transport.Protocol, user transport.InteractionProtocol, input *os.File, brief []byte) *interactiveInvocation {
	return &interactiveInvocation{
		td: td, protocol: protocol, user: user, input: input, brief: brief,
		awaiting: map[string]struct{}{}, alerts: noAlerts{},
		records: make(chan providerjson.Value, 16), chunks: make(chan []byte, 16), outbound: make(chan interactionFrame, outboundFrames), written: make(chan string, 16),
		outputLost: make(chan struct{}), protocolDone: make(chan struct{}), writerDone: make(chan struct{}), closerDone: make(chan struct{}), done: make(chan struct{}),
	}
}

// Observe is called by the sole stdout capture worker, after raw bytes are saved.
// Backpressure is bounded; the independent stdin writer prevents a protocol
// response from blocking capture. A failed protocol continues draining raw output.
func (c *interactiveInvocation) Observe(data []byte) {
	copyData := bytes.Clone(data)
	select {
	case c.chunks <- copyData:
	case <-c.protocolDone:
	}
}

// endOutput ends the conversation when the provider's output does, not when its
// process exits: a provider that waits for the end of its input would never exit.
// The same holds for output that could not be saved, as its answer never arrives.
func (c *interactiveInvocation) endOutput(lost error) {
	if lost != nil {
		close(c.outputLost)
		return
	}
	close(c.chunks)
	close(c.records)
}

func (c *interactiveInvocation) ObserveRecord(v providerjson.Value) error {
	select {
	case c.records <- v:
	case <-c.protocolDone:
	}
	return nil
}

func (c *interactiveInvocation) start(budget *budgetOwner, clock expiry.Clock, startErr error) {
	c.budget, c.clock = budget, clock
	if startErr == nil && c.user != nil {
		c.alerts.Begin()
	}
	go c.writeFrames()
	go c.closeOnCompletion(budget.workContext)
	go func() {
		defer close(c.done)
		if startErr == nil {
			c.fault = c.run()
			c.stopAwaiting()
		}
		// A start can fail after the provider runs. It then has no conversation.
		c.failed = c.failed || startErr != nil || c.fault != nil || c.protocol.Complete() != nil
		c.limitProvider()
		close(c.protocolDone)
		// A clean Done leaves input to the writer, which closes it after the last
		// queued frame; any other end closes now so a stalled writer cannot hold it.
		if c.fault != nil || !c.finished {
			c.closeInput()
		}
		c.closeOutbound()
		c.settleFault = c.settle()
		// Others see the end only after every receipt of the writer is saved.
		if startErr == nil && c.user != nil {
			c.fault = errors.Join(c.fault, c.td.CloseInbox())
		}
		<-c.closerDone
		// The writer can fail after the output of a finished turn has ended.
		c.failed = c.failed || c.failure() != nil
		c.limitProvider()
	}()
}

func (c *interactiveInvocation) closeOnCompletion(ctx context.Context) {
	defer close(c.closerDone)
	select {
	case <-ctx.Done():
	case <-c.writerDone:
	}
	c.closeInput()
}

func (c *interactiveInvocation) writeFrames() {
	defer close(c.writerDone)
	for frame := range c.outbound {
		data := append(bytes.Clone(frame.data), '\n')
		if c.validateProject != nil {
			if err := c.validateProject(c.budget.workContext); err != nil {
				c.writeFault = err
				return
			}
		}
		n, err := c.input.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		if err != nil {
			c.writeFault = err
			return
		}
		// The engine takes receipts until this writer ends, so none is lost.
		if frame.messageID != "" {
			c.written <- frame.messageID
		}
	}
}

// settle waits for the writer and saves its last receipts, then the end of a
// turn that finished. Input or the frame queue is already closed.
func (c *interactiveInvocation) settle() error {
	var fault error
	for {
		select {
		case id := <-c.written:
			fault = errors.Join(fault, c.recordSent(id))
		case <-c.writerDone:
			return errors.Join(fault, c.recordClosed())
		}
	}
}

// Complete waits for the end of the output, which the capture worker reports.
func (c *interactiveInvocation) Complete() error {
	<-c.done
	return c.failure()
}

// failure is called only after the protocol and writer workers have joined.
func (c *interactiveInvocation) failure() error {
	if c.user == nil {
		return c.completionError()
	}
	return errors.Join(c.completionError(), c.settleFault)
}

func (c *interactiveInvocation) userChannel() bool {
	return c != nil && c.user != nil
}

func (c *interactiveInvocation) completionDiagnostic() string {
	err := c.completionError()
	switch {
	case err == nil:
		return ""
	case c.user == nil:
		return transport.ProtocolFault(err)
	default:
		return transport.InteractionFault(err)
	}
}

// Called only after the protocol and writer workers have joined. The protocol
// owns whether the native turn completed; that is independent of whether a
// concurrent user message, or a last question about it, reached stdin.
// Keep that delivery unknown; expected pipe closure cannot revoke completion,
// including that of a provider that ended by itself before the last frame.
// A machine reply is protocol state, so its write failure is never forgiven.
func (c *interactiveInvocation) completionError() error {
	protocolErr := c.protocol.Complete()
	writeErr := c.writeFault
	if c.user != nil && protocolErr == nil && pipeClosed(writeErr) {
		writeErr = nil
	}
	return errors.Join(c.fault, writeErr, c.closeFault, protocolErr)
}

// pipeClosed reports a write that found the pipe closed at either end.
func pipeClosed(err error) bool {
	return errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.EPIPE)
}

func (c *interactiveInvocation) run() error {
	frames, err := c.protocol.Start(c.brief)
	c.brief = nil
	if err != nil {
		return err
	}
	if err = c.apply(transport.InteractionUpdate{Outbound: frames}); err != nil {
		return err
	}
	timer := c.newInboxTimer()
	defer func() { timer.Stop() }()
	chunks, records, writerDone := c.chunks, c.records, c.writerDone
	for chunks != nil || records != nil {
		select {
		case <-c.budget.workContext.Done():
			return nil
		case v, ok := <-records:
			if !ok {
				records = nil
				continue
			}
			err = c.consumeRecord(v)
		case data, ok := <-chunks:
			if !ok {
				chunks = nil
				continue
			}
			err = c.consume(data)
		case <-c.outputLost:
			err = errOutputLost
		case id := <-c.written:
			err = c.recordSent(id)
		case <-writerDone:
			writerDone = nil
			err = c.writerEnded()
		case <-timer.C():
			err = c.pollInbox()
			timer = c.newInboxTimer()
		}
		c.limitProvider()
		if err != nil {
			return err
		}
	}
	return c.endStream()
}

func (c *interactiveInvocation) consume(data []byte) error {
	for len(data) > 0 {
		line, rest, complete := bytes.Cut(data, []byte{'\n'})
		if len(c.pending)+len(line) > controlrecord.MaxControlRecordSize {
			return controlrecord.ErrControlRecordTooBig
		}
		c.pending = append(c.pending, line...)
		if !complete {
			return nil
		}
		update, err := c.protocol.Receive(c.pending)
		c.pending = nil
		if err != nil {
			return err
		}
		if err = c.apply(update); err != nil {
			return err
		}
		data = rest
	}
	return nil
}

func (c *interactiveInvocation) endStream() error {
	if len(c.pending) == 0 {
		return nil
	}
	update, err := c.protocol.Receive(c.pending)
	c.pending = nil
	if err != nil {
		return err
	}
	return c.apply(update)
}

func (c *interactiveInvocation) newInboxTimer() expiry.Timer {
	if c.user == nil {
		return expiry.InactiveTimer{}
	}
	return c.clock.NewTimer(interactionPollInterval)
}

func (c *interactiveInvocation) apply(update transport.InteractionUpdate) error {
	c.followProgress(update.Progress)
	if c.user == nil {
		return c.applyMachine(update)
	}
	// A late native receipt remains in raw stdout, but cannot reopen the sealed
	// interaction boundary or turn uncertain delivery into a new send.
	if c.finished {
		return nil
	}
	if err := c.recordEvents(update.Events); err != nil {
		return err
	}
	for _, frame := range update.Outbound {
		if err := c.queue(interactionFrame{data: frame}); err != nil {
			return err
		}
	}
	if !update.Done {
		return nil
	}
	c.finished, c.closing = true, true
	c.stopAwaiting()
	// The native terminal event closes input, never signals a process. The
	// provider must exit naturally; otherwise the original supervisor budget wins,
	// or the limit on closing after a failed turn. Closed input also ends a blocked
	// write, so the writer's last receipt soon follows and the journal can close
	// after it.
	c.closeInput()
	c.closeOutbound()
	c.endTurn()
	if c.writerGone() {
		return errors.Join(c.closeFault, c.recordClosed())
	}
	return c.closeFault
}

// recordClosed ends the journal of a finished turn once the writer has ended.
func (c *interactiveInvocation) recordClosed() error {
	if err := c.flushWritten(); err != nil || !c.closing {
		return err
	}
	c.closing = false
	return c.record(taskinteraction.InteractionEvent{Kind: "closed"})
}

func (c *interactiveInvocation) followProgress(progress transport.Progress) {
	switch progress {
	case transport.ProgressUnchanged:
	case transport.ProgressBlocked:
		c.asked = true
	case transport.ProgressResumed:
		c.asked = false
	}
}

// endTurn judges the native turn at its Done.
func (c *interactiveInvocation) endTurn() {
	c.failed = c.failed || c.protocol.Complete() != nil
}

// limitProvider is the only place that starts or drops the limit on a provider that
// may never end by itself. It judges the state of the conversation, not the event
// that led to it, and runs after every event. So no order of events can skip it.
func (c *interactiveInvocation) limitProvider() {
	switch {
	case c.budget == nil:
	case c.failed || c.stopped || c.asked || c.inputLost():
		c.budget.providerBlocked()
	default:
		c.budget.providerResumed()
	}
}

// inputLost reports a provider that stopped reading before its turn ended. It must
// close by itself, as when Delegate closes the input. The turn can still complete,
// because its last output can follow, and an extension can start another run.
func (c *interactiveInvocation) inputLost() bool {
	return !c.finished && c.writerGone() && c.protocol.Complete() != nil
}

// recordEvents journals each event before the silence pause and the alert
// follow from it.
func (c *interactiveInvocation) recordEvents(events []taskinteraction.InteractionEvent) error {
	for _, event := range events {
		if event.Kind == "ready" {
			event = c.stampReady(event)
		}
		if err := c.record(event); err != nil {
			return err
		}
		switch event.Kind {
		case "request":
			if c.writerGone() {
				continue
			}
			c.awaiting[event.Request.ID] = struct{}{}
			c.askAlert(*event.Request)
		case "resolved":
			delete(c.awaiting, event.RequestID)
		}
	}
	c.syncSilencePause()
	return nil
}

func (c *interactiveInvocation) askAlert(request taskinteraction.InteractionRequest) {
	var deadline time.Time
	if c.budget != nil {
		deadline = c.budget.deadline
	}
	c.alerts.Asked(request, deadline)
}

// stampReady adds what the runner, not the adapter, owns: the journal version
// it can read and the budget deadline.
func (c *interactiveInvocation) stampReady(event taskinteraction.InteractionEvent) taskinteraction.InteractionEvent {
	if event.Capabilities != nil {
		capabilities := *event.Capabilities
		capabilities.Version = taskinteraction.CurrentVersion
		event.Capabilities = &capabilities
	}
	if c.budget != nil && !c.budget.deadline.IsZero() {
		event.Deadline = c.budget.deadline.UTC().Format(time.RFC3339Nano)
	}
	return event
}

// applyMachine validates every record, including those after Done. Events are
// refused before any outbound effect, and Done grants no later outbound.
func (c *interactiveInvocation) applyMachine(update transport.InteractionUpdate) error {
	if len(update.Events) != 0 {
		return transport.ErrMachineProtocolEvents
	}
	for _, frame := range update.Outbound {
		if err := c.queue(interactionFrame{data: frame}); err != nil {
			return err
		}
	}
	if !update.Done || c.finished {
		return nil
	}
	c.finished = true
	// Done ends the frame queue without blocking behind the writer. The writer
	// drains every earlier frame, then closes input; it never signals a process.
	// The provider must exit naturally; otherwise the original supervisor budget
	// wins, or the limit on closing after a failed turn.
	c.closeOutbound()
	c.endTurn()
	return nil
}

func (c *interactiveInvocation) closeOutbound() {
	c.outboundOnce.Do(func() { close(c.outbound) })
}

func (c *interactiveInvocation) queue(frame interactionFrame) error {
	if c.finished {
		return taskinteraction.ErrInteractionClosed
	}
	if c.writerGone() {
		return c.drop(frame)
	}
	select {
	case c.outbound <- frame:
		return nil
	default:
		return errors.New("native interaction output queue exhausted")
	}
}

func (c *interactiveInvocation) deliver() error {
	message, err := c.td.NextInteraction()
	if refusedOnly(err, taskinteraction.ErrInteractionClosed) {
		return c.endClosedInbox()
	}
	if refusedOnly(err, taskinteraction.ErrInteractionUnavailable) {
		return nil
	}
	if err != nil || message == nil {
		return c.recordFault(err)
	}
	if err = c.budget.authorize(Options{}, "interaction-delivery-authorized"); err != nil {
		return err
	}
	if message.Kind == "reply" {
		// A request takes one reply ever. The person's part ends here, even if
		// the adapter refuses the reply or the provider never reads it.
		delete(c.awaiting, message.RequestID)
		c.syncSilencePause()
	}
	frame, err := c.user.Encode(*message)
	if err != nil {
		return c.reject(message.ID, err.Error())
	}
	return c.queue(interactionFrame{data: frame, messageID: message.ID})
}

// endClosedInbox ends the conversation after a saved stop or a passed deadline
// closed the inbox. The command that saved the stop can end before it stops the
// provider, so a stop also starts the limit. The budget ends a task whose deadline
// passed. A crash can still remove a stop that is only visible. It ends nothing,
// and the next poll repeats the proof.
func (c *interactiveInvocation) endClosedInbox() error {
	stops, err := c.td.ReadDurableStopRecordsContext(context.Background())
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return nil
	}
	c.stopped = len(stops) > 0
	c.finished = true
	c.stopAwaiting()
	c.closeInput()
	return errors.Join(c.closeFault, err)
}

// drop ends a frame that the writer will never take. A machine protocol cannot
// go on without it; otherwise completionError judges the failed write once the
// turn has ended.
func (c *interactiveInvocation) drop(frame interactionFrame) error {
	switch {
	case c.user == nil:
		return errors.New("native interaction input closed")
	case frame.messageID == "":
		return nil
	default:
		return c.reject(frame.messageID, unreachable)
	}
}

func (c *interactiveInvocation) record(event taskinteraction.InteractionEvent) error {
	return c.recordFault(c.td.RecordInteraction(event))
}

// recordFault marks a fault of the interaction record as the cause that ends a
// conversation. An event that the record refuses, and a fault after the
// conversation already failed, have another cause.
func (c *interactiveInvocation) recordFault(err error) error {
	if err == nil || c.failed {
		return err
	}
	var tooLarge *taskinteraction.EventTooLargeError
	if errors.As(err, &tooLarge) && prooferr.Explains(tooLarge, err) {
		return err
	}
	for _, refusal := range []error{taskinteraction.ErrInteractionRequest, taskinteraction.ErrInteractionConflict, taskinteraction.ErrInteractionClosed} {
		if prooferr.DecisionIs(err, refusal) {
			return err
		}
	}
	return &transport.RecordFaultError{Cause: err}
}

func (c *interactiveInvocation) reject(id, reason string) error {
	return c.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: id, State: "rejected", Reason: reason}})
}

// writerEnded ends message delivery while the provider's output still counts.
// The frame that failed keeps its unknown delivery; the frames behind it never
// reached the provider.
func (c *interactiveInvocation) writerEnded() error {
	if c.writeFault != nil && (c.user == nil || !pipeClosed(c.writeFault)) {
		c.failed = true
	}
	if c.user == nil {
		return nil
	}
	if c.finished {
		return c.recordClosed()
	}
	c.stopAwaiting()
	// Others see the end only after every receipt of the writer is saved.
	err := errors.Join(c.flushWritten(), c.td.CloseInbox())
	for {
		select {
		case frame := <-c.outbound:
			err = errors.Join(err, c.drop(frame))
		default:
			return err
		}
	}
}

// refusedOnly reports whether err is the refusal alone. A lock or storage fault
// beside it fails the turn, as that fault does on its own.
func refusedOnly(err, refusal error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, refusal) })
}

// syncSilencePause tells the budget owner whether a person's answer is awaited.
func (c *interactiveInvocation) syncSilencePause() {
	if c.budget != nil {
		c.budget.setSilencePaused(len(c.awaiting) > 0)
	}
}

func (c *interactiveInvocation) stopAwaiting() {
	clear(c.awaiting)
	c.syncSilencePause()
}

// recordSent saves that a message reached the provider. A stop or deadline can
// end the interaction for others first; only a closed journal takes no receipt.
func (c *interactiveInvocation) recordSent(id string) error {
	state, err := c.td.JournaledInteraction()
	if err != nil {
		return c.recordFault(err)
	}
	if state.Closed {
		return nil
	}
	for _, delivery := range state.Deliveries {
		if delivery.MessageID == id && delivery.State == "unknown" {
			if err = c.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: id, State: "sent"}}); err != nil {
				return err
			}
		}
	}
	if observer, ok := c.user.(transport.WrittenObserver); ok {
		return c.recordEvents(observer.Written(id))
	}
	return nil
}

func (c *interactiveInvocation) closeInput() {
	c.closeOnce.Do(func() {
		c.inputClosed.Store(true)
		c.closeFault = c.input.Close()
	})
}

func (c *interactiveInvocation) pollInbox() error {
	// Once the inbox is closed, others see its waiting messages as rejected.
	if c.finished || c.writerGone() {
		return nil
	}
	return c.deliver()
}

func (c *interactiveInvocation) writerGone() bool {
	select {
	case <-c.writerDone:
		return true
	default:
		return false
	}
}

func (c *interactiveInvocation) flushWritten() error {
	for {
		select {
		case id := <-c.written:
			if err := c.recordSent(id); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// followClosing looks for a question that a provider asks after its input was
// closed, or after the writer ended, which closes it a moment later. Nobody can
// answer it, and it can keep the provider from closing.
// Without one, a provider that finished its work may take its time to close.
// A question during the turn needs no mark: the lost input limits that turn, and
// a turn that completes later went on past the question.
func (c *interactiveInvocation) followClosing(v providerjson.Value) {
	if observer, ok := c.protocol.(transport.ClosingObserver); ok && (c.inputClosed.Load() || c.writerGone()) {
		progress := observer.ObserveClosing(v)
		if c.protocol.Complete() == nil {
			c.followProgress(progress)
		}
	}
}

func (c *interactiveInvocation) consumeRecord(v providerjson.Value) error {
	c.followClosing(v)
	var update transport.InteractionUpdate
	var err error
	if protocol, ok := c.protocol.(transport.CurrentRecordInteractionProtocol); ok && protocol.UseRecordCapture() {
		update, err = protocol.ReceiveRecord(v)
	} else {
		var data []byte
		data, err = v.Raw(controlrecord.MaxControlRecordSize)
		if err == nil {
			update, err = c.protocol.Receive(data)
		}
	}
	if err != nil {
		return err
	}
	return c.apply(update)
}
