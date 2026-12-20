package settlement

import (
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// The observer is supplied only by the journal. Keeping this narrow
// decision callable proves that previous-boot history never probes an old PID.
// ProcessProbe observes whether one exact native incarnation is present.
type ProcessProbe func(processidentity.ProcessRef) (bool, error)

func Observe(intent infrastartup.StartupIntent, assumption *infrastartup.StartupAssumption, bootID string, now time.Time, present ProcessProbe) (Reason, error) {
	switch bootid.Compare(intent.Inputs.BootID, bootID) {
	case bootid.Different:
		return PreviousBoot, nil
	case bootid.Unknown:
		return "", infraorigin.ErrIdentity
	case bootid.Same:
		// Only this boot may interpret the saved native process incarnation.
	default:
		return "", infraorigin.ErrIdentity
	}
	if assumption == nil {
		expired, err := intent.Expired(now)
		if err != nil {
			return "", err
		}
		if !expired {
			return "", fmt.Errorf("%w: original unassumed startup deadline has not expired", infraorigin.ErrIdentity)
		}
		return UnassumedExpired, nil
	}
	reference, err := assumption.Process.Reference()
	if err != nil {
		return "", err
	}
	alive, err := present(reference)
	if err != nil {
		return "", err
	}
	if alive {
		return "", fmt.Errorf("%w: assumed startup incarnation remains present", infraorigin.ErrIdentity)
	}
	return AssumedAbsent, nil
}
