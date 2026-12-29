package refresh

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/worker"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

func TestLastRefreshTimerCompletionWakesQuit(t *testing.T) {
	tracker := session.New(t.Context())
	t.Cleanup(tracker.Stop)
	updates := make(chan tea.Msg, 1)
	if err := Start(tracker, func(msg tea.Msg) { updates <- msg }); err != nil {
		t.Fatal(err)
	}
	tracker.Stop()
	select {
	case msg := <-updates:
		if _, ok := msg.(worker.Finished); !ok {
			t.Fatalf("timer completion=%T", msg)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("last timer exited without waking the terminal to complete quit")
	}
}
