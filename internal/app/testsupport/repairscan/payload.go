package repairscan

import (
	"os"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// These public status tests remove the published queued-runner repair
// receipt, so status preparation must rescan the queue before it observes the
// task. This fixture has no listening socket, so healthy preparation runs two
// saved-client readiness probes before the task observation. Its scheduling
// receipt is already current, so no group command runs. A stale runner receipt
// adds a repair scan as the third status command, before the task observation,
// and republishes the same receipt. The public status control proves that
// sequence for every fixture.
const StatusOrdinal = 3

// repairScanPayload replaces the queue status payload at the entry of the
// repair-scan `status --json`, before the real command starts.
type repairScanPayload struct {
	path    string
	payload []byte

	mu      sync.Mutex
	entries int
	err     error
}

func (f *repairScanPayload) observe(event queueprotocol.CommandEvent) {
	if event.Stage != "entry" || !historicalcommand.Contains(event.Argv, "status", "--json") {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries++
	if f.entries == StatusOrdinal {
		f.err = os.WriteFile(f.path, f.payload, 0o600)
	}
}

func Inject(t *testing.T, path string, options *pueue.Options, payload []byte) {
	t.Helper()
	healthy, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fault := &repairScanPayload{path: path, payload: payload}
	options.Observer = fault.observe
	t.Cleanup(func() {
		fault.mu.Lock()
		defer fault.mu.Unlock()
		if fault.err != nil || fault.entries != StatusOrdinal {
			t.Errorf("repair-scan fault entries=%d err=%v, want injection at status %d", fault.entries, fault.err, StatusOrdinal)
		}
		if restoreErr := os.WriteFile(path, healthy, 0o600); restoreErr != nil {
			t.Error(restoreErr)
		}
	})
}
