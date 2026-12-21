package transactionread

import (
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// CurrentUnsettled reads the exact current intent and its settlement fence
// for a child write in the same lease transaction. The result is provisional.
func (r Reader) CurrentUnsettled(pin taskdir.RootPin, bootID string, reference infrastartup.StartupReference) (infrastartup.StartupIntent, error) {
	if err := reference.Validate(); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	var intent infrastartup.StartupIntent
	if err := r.tx.Read(recordpath.IntentName(reference.Sequence), &intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err := rootidentity.ValidateCurrentIntent(intent, pin, bootID); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err := reference.ValidateIntent(intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err := startupsettlement.RequireUnsettled(r, intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	return intent, nil
}
