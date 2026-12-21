package modeldiscovery

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
)

func TestModelDiscoverySupervisorFailuresRemainBlocked(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code string
	}{
		{name: "active work", err: grouprecord.ErrGroupMigrationBusy, code: "supervisor_migration_blocked"},
		{name: "external supervisor", err: grouprecord.ErrGroupMigrationUnsupported, code: "supervisor_migration_unsupported"},
		{name: "private upgrade", err: queueprotocol.ErrPrivateSupervisorMigrationRequired, code: "supervisor_upgrade_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog, exitCode := modelDiscoveryFailureCatalog(test.err, dispatchfailure.Classify(test.err, "not_created"))
			if exitCode != 2 || catalog.Status != "blocked" || catalog.ReasonCode != test.code || catalog.Complete || len(catalog.Models) != 0 || catalog.Source != "none" {
				t.Fatalf("supervisor safety refusal was misclassified: exit=%d catalog=%+v", exitCode, catalog)
			}
		})
	}
}
