package upgrade

import (
	"context"
	"errors"
	"io"
	"net"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// UpgradeClientPhase and UpgradeClientStep describe only locally executed work.
// They do not describe the resident's operation or authorize a retry.
type (
	UpgradeClientPhase string
	UpgradeClientStep  string
)

const (
	UpgradeClientPrepare               UpgradeClientPhase = "prepare"
	UpgradeClientHandshake             UpgradeClientPhase = "handshake"
	UpgradeClientMutation              UpgradeClientPhase = "mutation"
	UpgradeClientOwnerProbe            UpgradeClientStep  = "owner_probe"
	UpgradeClientContextStage          UpgradeClientStep  = "context_stage"
	UpgradeClientContextCapture        UpgradeClientStep  = "context_capture"
	UpgradeClientInstallationSelection UpgradeClientStep  = "installation_selection"
	UpgradeClientRoutingValidation     UpgradeClientStep  = "routing_validation"
	UpgradeClientIdentity              UpgradeClientStep  = "client_identity"
	UpgradeClientServingRelease        UpgradeClientStep  = "serving_release"
	UpgradeClientEstablishment         UpgradeClientStep  = "establishment"
	UpgradeClientRecords               UpgradeClientStep  = "records"
	UpgradeClientDial                  UpgradeClientStep  = "dial"
	UpgradeClientPeerAuthentication    UpgradeClientStep  = "peer_authentication"
	UpgradeClientEndpointValidation    UpgradeClientStep  = "endpoint_validation"
	UpgradeClientRequestWrite          UpgradeClientStep  = "request_write"
	UpgradeClientReplyRead             UpgradeClientStep  = "reply_read"
	UpgradeClientReplyValidation       UpgradeClientStep  = "reply_validation"
	UpgradeClientCleanup               UpgradeClientStep  = "cleanup"
)

// UpgradeClientFailureError retains the original error graph. The client owns these
// observations; the resident alone owns admission and accepted outcomes.
type UpgradeClientFailureError struct {
	Phase          UpgradeClientPhase
	Step           UpgradeClientStep
	OutcomeUnknown bool
	cause          error
}

func (*UpgradeClientFailureError) Error() string   { return "supervisor upgrade client failed" }
func (e *UpgradeClientFailureError) Unwrap() error { return e.cause }

// WrapUpgradeClientFailure preserves a more specific inner observation.
func WrapUpgradeClientFailure(phase UpgradeClientPhase, step UpgradeClientStep, unknown bool, cause error) error {
	if cause == nil {
		return nil
	}
	var existing *UpgradeClientFailureError
	if errors.As(cause, &existing) {
		return cause
	}
	return &UpgradeClientFailureError{Phase: phase, Step: step, OutcomeUnknown: phase == UpgradeClientMutation && unknown, cause: cause}
}

// CauseCategory uses typed causes only. No raw error text crosses this boundary.
func (e *UpgradeClientFailureError) CauseCategory() string {
	switch {
	case errors.Is(e.cause, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(e.cause, context.Canceled):
		return "canceled"
	case prooferr.DecisionIs(e.cause, infraorigin.ErrIdentity):
		return "identity"
	case errors.Is(e.cause, infraprotocol.ErrOwnerIncompatible):
		return "protocol"
	}
	var network *net.OpError
	if errors.As(e.cause, &network) || errors.Is(e.cause, io.EOF) || errors.Is(e.cause, io.ErrUnexpectedEOF) || errors.Is(e.cause, io.ErrShortWrite) {
		return "transport"
	}
	return "operational"
}
