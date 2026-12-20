package restartstate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// RuntimeRestartReference is bounded correlation data, never Start authority.
// Infrastructure owns its canonical startup-token parser and immutable intent.
type RuntimeRestartReference string

type RuntimeRestartPhase string

const (
	RuntimeRestartRequested         RuntimeRestartPhase = "requested"
	RuntimeRestartShutdownPending   RuntimeRestartPhase = "shutdown_pending"
	RuntimeRestartDaemonClosed      RuntimeRestartPhase = "daemon_closed"
	RuntimeRestartSuccessorAccepted RuntimeRestartPhase = "successor_accepted"
	RuntimeRestartReady             RuntimeRestartPhase = "ready"
)

var (
	ErrPrivateRuntimeRestartPending              = prooferr.NewVerdict("private runtime restart is pending")
	ErrPrivateRuntimeRestartAuthorization        = errors.New("private runtime restart authorization is unavailable")
	ErrPrivateRuntimeRestartReferenceNotRetained = prooferr.NewVerdict("private runtime restart reference is not retained")
)

// PrivateRuntimeRestartError preserves the cause and a path-free classification.
type PrivateRuntimeRestartError struct {
	ReasonCode string
	Err        error
	diagnostic error
}

func (e *PrivateRuntimeRestartError) Error() string { return e.Err.Error() }

func (e *PrivateRuntimeRestartError) Unwrap() error { return e.Err }

// DiagnosticCause preserves a handled ordinary command failure separately
// from its semantic pending observation, as PrivateEndpointObservation does.
// Independent execution/storage/identity/cleanup faults are never projected.
func (e *PrivateRuntimeRestartError) DiagnosticCause() error { return e.diagnostic }

// PrivateRuntimeRestartObservation is a copy of one retained lifecycle record.
// Ready records describe completed handoffs, not current provider authentication.
type PrivateRuntimeRestartObservation struct {
	From                   RuntimeRestartReference     `json:"from"`
	Binding                supervisorref.SupervisorRef `json:"binding"`
	Phase                  RuntimeRestartPhase         `json:"phase"`
	Successor              RuntimeRestartReference     `json:"successor,omitempty"`
	SuccessorBirthRecorded bool                        `json:"successor_birth_recorded,omitempty"`
}

func ValidateReference(reference RuntimeRestartReference) error {
	const maxReferenceBytes = 256
	if len(reference) == 0 || len(reference) > maxReferenceBytes || !utf8.ValidString(string(reference)) ||
		strings.IndexFunc(string(reference), func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return fmt.Errorf("%w: invalid runtime restart correlation", protocol.ErrBinding)
	}
	return nil
}

func ReferenceNotRetained() error {
	return &PrivateRuntimeRestartError{ReasonCode: "restart_reference_not_retained", Err: ErrPrivateRuntimeRestartReferenceNotRetained}
}

func RetirementLimit(cause error) error {
	return &PrivateRuntimeRestartError{ReasonCode: "successor_retirement_limit", Err: prooferr.Classify(protocol.ErrBinding, cause)}
}

// HistoricalOwnerPending keeps the tagged owner detail diagnostic only: its
// leaf is not a classified wire cause and must not turn pending into a fault.
// An ended operation context stays visible as that context's own cause.
func HistoricalOwnerPending(ctx context.Context, observed error) error {
	return &PrivateRuntimeRestartError{ReasonCode: "historical_owner_pending", Err: prooferr.Classify(ErrPrivateRuntimeRestartPending, ctx.Err()), diagnostic: observed}
}

func Pending(reason string, cause error) error {
	return &PrivateRuntimeRestartError{ReasonCode: reason, Err: prooferr.Classify(ErrPrivateRuntimeRestartPending, cause)}
}

// ShutdownPending preserves the observation for diagnostics without
// treating its uncertain result as another failed restart decision.
func ShutdownPending(observation error) error {
	return &PrivateRuntimeRestartError{ReasonCode: "daemon_shutdown_pending", Err: ErrPrivateRuntimeRestartPending, diagnostic: observation}
}

func ShutdownRetry(err error) error {
	return &PrivateRuntimeRestartError{ReasonCode: "daemon_shutdown_retry", Err: ErrPrivateRuntimeRestartPending, diagnostic: err}
}
