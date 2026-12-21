package settlement

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Reason string

const (
	UnassumedExpired Reason = "unassumed-expired"
	AssumedAbsent    Reason = "assumed-absent"
	PreviousBoot     Reason = "previous-boot"
	ServingReleased  Reason = "serving-released"
)

// The journal alone writes settlement under the actual instance lease. This
// immutable observation is neither a successor choice nor permission to Start.
// Empty evidence digests mean whole canonical absence at settlement time.
type Record struct {
	Protocol          int                           `json:"protocol"`
	Startup           infrastartup.StartupReference `json:"startup"`
	AssumptionSHA256  string                        `json:"assumption_sha256"`
	PublicationSHA256 string                        `json:"publication_sha256"`
	ObservedBootID    string                        `json:"observed_boot_id"`
	SettledAt         string                        `json:"settled_at"`
	Reason            Reason                        `json:"reason"`
}

func (s Record) Validate(intent infrastartup.StartupIntent) error {
	if s.Protocol != infraprotocol.RecordProtocolVersion {
		return infraorigin.ErrIdentity
	}
	if err := s.Startup.ValidateIntent(intent); err != nil {
		return err
	}
	observed, err := infraprotocol.CanonicalStartupTime(s.SettledAt)
	if err != nil {
		return err
	}
	for _, digest := range []string{s.AssumptionSHA256, s.PublicationSHA256} {
		if digest != "" && taskdigest.ValidateSHA256(digest) != nil {
			return infraorigin.ErrIdentity
		}
	}
	if s.PublicationSHA256 != "" && s.AssumptionSHA256 == "" {
		return infraorigin.ErrIdentity
	}
	return s.validateReason(intent, observed)
}

func (s Record) validateReason(intent infrastartup.StartupIntent, observed time.Time) error {
	relation := bootid.Compare(intent.Inputs.BootID, s.ObservedBootID)
	switch s.Reason {
	case PreviousBoot:
		if relation != bootid.Different {
			return infraorigin.ErrIdentity
		}
	case AssumedAbsent:
		if relation != bootid.Same || s.AssumptionSHA256 == "" {
			return infraorigin.ErrIdentity
		}
	case ServingReleased:
		if relation != bootid.Same || s.AssumptionSHA256 == "" || s.PublicationSHA256 == "" {
			return infraorigin.ErrIdentity
		}
	case UnassumedExpired:
		if relation != bootid.Same || s.AssumptionSHA256 != "" || s.PublicationSHA256 != "" {
			return infraorigin.ErrIdentity
		}
		return validateUnassumedSettlementExpiry(intent, observed)
	default:
		return infraorigin.ErrIdentity
	}
	return nil
}

func validateUnassumedSettlementExpiry(intent infrastartup.StartupIntent, observed time.Time) error {
	expired, err := intent.Expired(observed)
	if err != nil || !expired {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}
