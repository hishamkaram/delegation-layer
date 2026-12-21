package selfassumption

import (
	"fmt"
	"time"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// RequireTimely applies the original deadline at the instant the assuming
// process has been identified inside the journal transaction.
func RequireTimely(intent infrastartup.StartupIntent, now time.Time) error {
	expired, err := intent.Expired(now)
	if err != nil {
		return err
	}
	if expired {
		return fmt.Errorf("%w: original startup deadline expired before assumption", infraorigin.ErrIdentity)
	}
	return nil
}
