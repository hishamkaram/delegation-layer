package callbackrecovery

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func BindPublished(t *testing.T, owner *componentfixture.Owner, setup pueue.Options, client, daemon string) *pueue.Client {
	t.Helper()
	before := len(owner.DaemonWaits())
	var candidate *pueue.Client
	err := pueue.WithBootstrapLockContext(t.Context(), owner.Root(), func(ctx context.Context) error {
		var prepareErr error
		candidate, prepareErr = pueue.PreparePrivateForMigrationWithLock(ctx, client, daemon, owner.Root(), owner.SetupOptions(setup))
		owner.OwnClient(candidate, prepareErr)
		return prepareErr
	})
	owner.OwnDaemonClients(candidate, before)
	if err != nil {
		t.Fatal(err)
	}
	if len(owner.DaemonWaits()) != before {
		t.Fatal("binding a published callback candidate started a daemon")
	}
	return candidate
}
