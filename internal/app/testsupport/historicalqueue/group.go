package historicalqueue

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func ObserveGroup(t *testing.T, statusPath string, options *pueue.Options, groupName string) <-chan error {
	t.Helper()
	if err := os.WriteFile(statusPath, []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	observerErrors := make(chan error, 1)
	options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" {
			return
		}
		var observationErr error
		if historicalcommand.Contains(event.Argv, "group", "add") {
			// The finite client does not persist group changes. Reuse the
			// established status update at its actual command boundary.
			observationErr = AddGroup(statusPath, groupName)
		} else if !historicalcommand.Contains(event.Argv, "--help") && (historicalcommand.Contains(event.Argv, "add") || historicalcommand.Contains(event.Argv, "enqueue")) {
			observationErr = errors.New("explicit migration replayed an ordinary task queue mutation")
		}
		if observationErr != nil {
			select {
			case observerErrors <- observationErr:
			default:
			}
		}
	}
	return observerErrors
}
