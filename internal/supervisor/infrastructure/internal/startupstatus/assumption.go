package startupstatus

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func UnassumedPending(intent infrastartup.StartupIntent, assumption *infrastartup.StartupAssumption) (bool, error) {
	if assumption != nil {
		return false, nil
	}
	expired, err := intent.Expired(time.Now())
	if err != nil {
		return false, err
	}
	boot, err := bootid.Current()
	if err != nil {
		return false, err
	}
	return bootid.Compare(intent.Inputs.BootID, boot) == bootid.Same && !expired, nil
}
