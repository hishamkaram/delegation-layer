package transporttest

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
)

// HangLimit only detects work that never finishes; no test measures it. One
// command's completion includes parsing its captured output, which took up to 8
// seconds under the race detector on an overloaded host.
const HangLimit = time.Minute

// WaitPending waits for a released command to finish on its own.
func WaitPending(t *testing.T, pending *transport.Pending) transport.CommandResult {
	t.Helper()
	select {
	case <-pending.Done():
	case <-time.After(HangLimit):
		t.Fatal("finite fake process did not exit")
	}
	result, done := pending.Result()
	if !done {
		t.Fatal("pending result was not published after done")
	}
	return result
}
