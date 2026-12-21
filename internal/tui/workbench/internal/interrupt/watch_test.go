package interrupt

import (
	"fmt"
	"os"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSignalWatcherRetainsDroppedAndBufferedNotifications(t *testing.T) {
	for _, buffered := range []bool{false, true} {
		t.Run(fmt.Sprintf("already-stopped-%t", buffered), func(t *testing.T) {
			signals := make(chan os.Signal, 1)
			done := make(chan struct{})
			joined := make(chan os.Signal, 1)
			signals <- syscall.SIGHUP
			if buffered {
				close(done)
			}
			Watch(signals, done, joined, func(tea.Msg) {
				// A terminated program's Send drops this message. No model
				// update is needed to preserve the actual notification.
				if !buffered {
					close(done)
				}
			})
			if actual := <-joined; actual != syscall.SIGHUP {
				t.Fatalf("actual hangup was lost without a rendered message: %v", actual)
			}
		})
	}
}
