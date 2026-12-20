package refresh

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/worker"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

type Tick struct{}

// Start is a session-owned observation worker, rather than an unjoined
// renderer command. Its timer and worker both close when reads are cancelled.
func Start(tracker *session.Tracker, publish func(tea.Msg)) error {
	_, err := tracker.Start(session.Read, session.Reference{Description: "view refresh timer"}, func(ctx context.Context) error {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				publish(Tick{})
			}
		}
	}, func(_ uint64, err error) { publish(worker.Finished{Err: err}) })
	return err
}
