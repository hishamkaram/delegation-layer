package disposition

import (
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

type PreparationCondition string

const (
	PreparationOK           PreparationCondition = "ok"
	PreparationPending      PreparationCondition = "pending"
	PreparationBusy         PreparationCondition = "busy"
	PreparationIncompatible PreparationCondition = "incompatible"
	PreparationRefused      PreparationCondition = "refused"
	PreparationFault        PreparationCondition = "fault"
	PreparationTimeout      PreparationCondition = "timeout"
)

func (c PreparationCondition) Validate() error {
	switch c {
	case PreparationOK, PreparationPending, PreparationBusy, PreparationIncompatible,
		PreparationRefused, PreparationFault, PreparationTimeout:
		return nil
	default:
		return infraorigin.ErrIdentity
	}
}
