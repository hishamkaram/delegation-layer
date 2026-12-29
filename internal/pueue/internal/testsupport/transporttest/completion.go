package transporttest

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// WaitPending waits for a released command to finish on its own.
func WaitPending(t *testing.T, pending *transport.Pending) transport.CommandResult {
	t.Helper()
	select {
	case <-pending.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("finite fake process did not exit")
	}
	result, done := pending.Result()
	if !done {
		t.Fatal("pending result was not published after done")
	}
	return result
}
