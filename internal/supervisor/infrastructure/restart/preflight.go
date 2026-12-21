package restart

import (
	"errors"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

type RuntimeRestartCustody string

const (
	RuntimeRestartCustodyAvailable   RuntimeRestartCustody = "available"
	RuntimeRestartCustodyUnavailable RuntimeRestartCustody = "unavailable"
	RuntimeRestartCustodyUnknown     RuntimeRestartCustody = "unknown"
)

func (c RuntimeRestartCustody) Validate() error {
	switch c {
	case RuntimeRestartCustodyAvailable, RuntimeRestartCustodyUnavailable, RuntimeRestartCustodyUnknown:
		return nil
	default:
		return infraorigin.ErrIdentity
	}
}

// RuntimeRestartPreflight is a dated custody observation, never permission to
// stop/start, root-wide quiescence, admission readiness, or provider login.
type RuntimeRestartPreflight struct {
	Protocol   int                     `json:"protocol"`
	From       RuntimeRestartReference `json:"from"`
	Custody    RuntimeRestartCustody   `json:"custody"`
	ObservedAt string                  `json:"observed_at"`
}

func (p RuntimeRestartPreflight) Validate() error {
	if p.Protocol != infraprotocol.RuntimeRestartProtocolVersion {
		return infraprotocol.ErrOwnerIncompatible
	}
	_, stampErr := infraprotocol.CanonicalStartupTime(p.ObservedAt)
	return errors.Join(p.From.Validate(), p.Custody.Validate(), stampErr)
}
