package startupstatus

import (
	"context"
	"time"

	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Missing publication is pending only while an unassumed attempt retains its
// original deadline. An assumed resident is not expired by that startup clock.
func PublicationPending(intent infrastartup.StartupIntent, evidence startupsettlement.Evidence) (bool, error) {
	if evidence.Assumption != nil {
		return evidence.Publication == nil, nil
	}
	expired, err := intent.Expired(time.Now())
	if err != nil {
		return false, err
	}
	if expired {
		return false, context.DeadlineExceeded
	}
	return true, nil
}
