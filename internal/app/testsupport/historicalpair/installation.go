package historicalpair

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PublishLegacy preserves A’s Wait ownership while binding the installed B transport.
func PublishLegacy(t *testing.T, owner *componentfixture.Owner, store *taskdir.Store, predecessor supervisorref.SupervisorRef, setup pueue.Options, clientB string) (supervisorref.SupervisorRef, *pueue.Client) {
	t.Helper()
	historical := predecessor
	historical.ExecutableIdentity = ""
	// Frozen main-era record data; these values are never derived from programs.
	historical.ClientSHA256, historical.DaemonSHA256 = strings.Repeat("a", 64), strings.Repeat("b", 64)
	options := setup
	options.RuntimeClientExecutable = clientB
	legacy, err := pueue.NewClient(historical, options)
	owner.OwnClient(legacy, err)
	if err != nil {
		t.Fatal(err)
	}
	// Preserve the original options and existing A Wait. Its supported cleanup
	// can use installed B transport even after A's installation disappears.
	owner.OwnDaemonClients(legacy, 0)
	if err = os.Remove(filepath.Join(store.Root, ".supervisor", "supervisor.identity.json")); err != nil {
		t.Fatal(err)
	}
	generationrecord.WritePrivate(t, store, historical)
	return historical, legacy
}
