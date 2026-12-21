package settlement

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ValidateBoot(intent infrastartup.StartupIntent, pin taskdir.RootPin, bootID string) error {
	switch bootid.Compare(intent.Inputs.BootID, bootID) {
	case bootid.Same:
		return rootidentity.ValidateCurrentIntent(intent, pin, bootID)
	case bootid.Different:
		return rootidentity.ValidateHistoricalIntent(intent, pin)
	case bootid.Unknown:
		return infraorigin.ErrIdentity
	default:
		return infraorigin.ErrIdentity
	}
}
