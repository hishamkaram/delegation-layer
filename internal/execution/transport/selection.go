package transport

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

var (
	ErrMachineProtocolEvents    = errors.New("machine protocol update carries user interaction events")
	ErrProtocolIdentityObserver = errors.New("a native protocol is the sole stdout observer; identity observer must be nil")
)

// IdentityObserver observes stdout without deciding publication. It must retain
// bounded parser state, continue accepting bytes after semantic faults, and only
// report validated identities through its runner-owned callback.
type IdentityObserver interface {
	Observe([]byte)
	Complete() error
}

// RecordIdentityObserver consumes a complete captured record without retaining
// its bytes. The core expires the reader after observation completes.
type RecordIdentityObserver interface {
	ObserveRecord(providerjson.Value) error
}

// RecordInteractionProtocol adds bounded record views to native protocols.
type RecordInteractionProtocol interface {
	ReceiveRecord(providerjson.Value) (InteractionUpdate, error)
}

// CurrentRecordInteractionProtocol opts the current provider protocol into
// callback-scoped record capture. Historical protocols may retain the record
// method for replay compatibility, but must return false so live processing
// keeps its historical line-framing semantics.
type CurrentRecordInteractionProtocol interface {
	RecordInteractionProtocol
	UseRecordCapture() bool
}

// Protocol only translates a native machine protocol. The runner owns all I/O,
// persistence, deadlines and process lifetime on one transport. Calls are
// serialized. Complete must change nothing. It runs when an update reports Done or
// the provider stops reading, to see how the turn stands, and again after the stream
// ends, possibly more than once. Only its result after the stream ends is final, and
// it must not change any more.
type Protocol interface {
	Start(brief []byte) ([][]byte, error)
	Receive(line []byte) (InteractionUpdate, error)
	Complete() error
}

// ClosingObserver opts a protocol into a limit on a provider that must close by
// itself once its input is closed, by the runner or by the provider. After a failed
// conversation the limit starts at once, and also when the provider stops reading
// before its turn ends; a turn that then completes drops it. After a completed one, it
// starts when a record shows that the provider waits for an answer, which cannot
// arrive any more.
type ClosingObserver interface {
	ObserveClosing(providerjson.Value) Progress
}

// InteractionProtocol adds the optional user channel to the same transport.
// Encode translates one durable user message into a native frame.
type InteractionProtocol interface {
	Protocol
	Encode(taskinteraction.InteractionMessage) ([]byte, error)
}

// WrittenObserver is implemented by an interactive protocol whose provider never
// confirms an answer. Written is called once after a message is fully written.
// The protocol decides which events follow, so it alone resolves a request once.
type WrittenObserver interface {
	Written(messageID string) []taskinteraction.InteractionEvent
}

const interactionFaultPrefix = "interactive protocol did not complete: "

// ProtocolFault is the invocation error sealed for a machine protocol that
// ended with err. Provider interpreters read it back to explain a refusal.
func ProtocolFault(err error) string {
	return "native protocol did not complete: " + err.Error()
}

// InteractionFault is the invocation error sealed for an interactive protocol
// that ended with err. Provider interpreters read it back to explain a refusal.
func InteractionFault(err error) string {
	return interactionFaultPrefix + err.Error()
}

// IsInteractionFault reports whether a sealed error is an InteractionFault.
func IsInteractionFault(sealed string) bool { return strings.HasPrefix(sealed, interactionFaultPrefix) }

// InteractionUpdate is a bounded protocol transition. Outbound frames omit the
// newline, which is supplied by the execution core. Done closes native stdin.
// Events belong to the user interaction journal; a machine Protocol that
// returns them is rejected.
type InteractionUpdate struct {
	Outbound [][]byte
	Events   []taskinteraction.InteractionEvent
	Progress Progress
	Done     bool
}

// Progress is what a transition tells about a provider that can be held up by a
// question nobody can answer. The runner owns the limit that follows from it.
type Progress uint8

const (
	// ProgressUnchanged tells nothing new.
	ProgressUnchanged Progress = iota
	// ProgressBlocked means that the provider may never go on by itself.
	ProgressBlocked
	// ProgressResumed means that the provider went on.
	ProgressResumed
)

// ValidateProtocolSelection is the canonical transport selection rule. A
// non-interactive task uses finite stdin or a machine Protocol. An interactive
// task uses only the user InteractionProtocol. Every other combination is
// refused before provider Start.
func ValidateProtocolSelection(interactive, hasProtocol, hasInteraction bool) error {
	if (interactive && hasInteraction && !hasProtocol) || (!interactive && !hasInteraction) {
		return nil
	}
	return taskinteraction.ErrInteractionUnavailable
}

// Select normalizes a validated transport to the engine's protocol and
// optional user channel. Both names hold the same value for interaction,
// so optional record methods remain visible to the engine.
func Select(interactive bool, machine Protocol, user InteractionProtocol, observer IdentityObserver) (Protocol, InteractionProtocol, error) {
	if err := ValidateProtocolSelection(interactive, machine != nil, user != nil); err != nil {
		return nil, nil, err
	}
	// Historical Interaction supersedes a supplied Identity observer, which is
	// never invoked. Only a machine Protocol refuses the unused observer.
	if machine != nil && observer != nil {
		return nil, nil, ErrProtocolIdentityObserver
	}
	if user != nil {
		return user, user, nil
	}
	return machine, nil, nil
}
