package callbackrecovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func RequireNoIntent(t *testing.T, root string) {
	t.Helper()
	for _, directory := range []string{".supervisor", "inspection-group"} {
		if _, err := os.Stat(filepath.Join(root, directory, "migration.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("callback preparation created %s migration intent: %v", directory, err)
		}
	}
}

func RequirePending(t *testing.T, store *taskdir.Store, current *pueue.Client) {
	t.Helper()
	// Recovery alone cannot retire the historical alias. Explicit migration
	// must first let the existing private owner finish that committed edge.
	recoveryErr := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		return supervisorgeneration.RecoverInspectionGroupGenerationWithLock(ctx, store, current, false)
	})
	causeassert.Require(t, "direct recovery precondition", recoveryErr, queueprotocol.ErrPrivateSupervisorMigrationRequired)
}

func RequireRetained(t *testing.T, store *taskdir.Store, selected supervisorref.SupervisorRef, legacy grouprecord.GroupRequestRecord) {
	t.Helper()
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found || published != selected || supervisorref.SameSupervisorIdentity(legacy.Supervisor, published) {
		t.Fatalf("fixture did not publish B beyond original head A: published=%+v found=%t err=%v", published, found, err)
	}
	alias, found, err := recoveryalias.Read(store.Root)
	if err != nil || !found || !supervisorref.SameSupervisorIdentity(alias, legacy.Supervisor) {
		t.Fatalf("fixture did not retain original alias A: alias=%+v found=%t err=%v", alias, found, err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || migrated || head != legacy {
		t.Fatalf("fixture advanced the original head before retry: head=%+v migrated=%t err=%v", head, migrated, err)
	}
}

func RequireRetiredAlias(t *testing.T, root string) {
	t.Helper()
	if present, aliasErr := recoveryalias.Present(root); aliasErr != nil || present {
		t.Fatalf("callback migration retained predecessor alias: present=%t err=%v", present, aliasErr)
	}
	for _, name := range []string{"legacy-pueue.yml", "legacy-supervisor.json", "legacy-pueue.pending", "legacy-supervisor.pending.json"} {
		if _, aliasErr := os.Stat(filepath.Join(root, ".supervisor", name)); !errors.Is(aliasErr, os.ErrNotExist) {
			t.Fatalf("callback migration retained alias artifact %s: %v", name, aliasErr)
		}
	}
}
