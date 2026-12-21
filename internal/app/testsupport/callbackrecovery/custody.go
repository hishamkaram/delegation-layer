package callbackrecovery

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Replacement describes the missing predecessor and the selected pair.
// The component still owns every client, daemon and Wait.
type Replacement struct {
	Files          historicalpair.Files
	Predecessor    supervisorref.SupervisorRef
	Client, Daemon string
}

func (replacement Replacement) RetainShutdown(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, previous componentfixture.DaemonWait) {
	t.Helper()
	options := setup
	options.RuntimeClientExecutable = replacement.Client
	transport, err := pueue.NewClient(replacement.Predecessor, options)
	owner.OwnClient(transport, err)
	if err != nil {
		t.Fatal(err)
	}
	owner.OwnDaemonClients(transport, 0)
	config := testfile.Read(t, replacement.Predecessor.ConfigPath)
	t.Cleanup(func() {
		select {
		case <-previous.Done():
			return
		default:
		}
		// A failed callback preparation may have replaced the config before
		// retiring A. Restore only the fixture-owned bytes needed by A's
		// retained shutdown client; the component then stops and joins A.
		if restoreErr := os.WriteFile(replacement.Predecessor.ConfigPath, config, 0o600); restoreErr != nil {
			t.Error(restoreErr)
		}
	})
}

func Finish(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, observerErrors <-chan error) {
	t.Helper()
	select {
	case observerErr := <-observerErrors:
		t.Fatal(observerErr)
	default:
	}
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), setup)
	defer cancel()
	waits := owner.DaemonWaits()
	if err := owner.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
}
