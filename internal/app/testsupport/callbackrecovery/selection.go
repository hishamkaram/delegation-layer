package callbackrecovery

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/installedpair"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (r Replacement) RequireCandidate(t *testing.T, selected supervisorref.SupervisorRef) {
	t.Helper()
	installedpair.Require(t, selected, r.Client, r.Daemon)
	alias, found, err := recoveryalias.Read(r.Files.Root)
	if err != nil || !found || !supervisorref.SameSupervisorIdentity(alias, r.Predecessor) || supervisorref.SameSupervisorIdentity(selected, r.Predecessor) {
		t.Fatalf("callback preparation did not retain original A and distinct B: alias=%+v found=%t err=%v", alias, found, err)
	}
	RequireNoIntent(t, r.Files.Root)
}

func RequireBusyTarget(t *testing.T, store *taskdir.Store, selected supervisorref.SupervisorRef) {
	t.Helper()
	proposals, err := inspectiongroup.PreparedGroupMigrationSuccessors(t.Context(), store)
	if err != nil || len(proposals) != 1 || proposals[0] != selected {
		t.Fatalf("busy callback lost selected inspection B: proposals=%+v err=%v", proposals, err)
	}
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error {
		matches, matchErr := pueue.PrivateMigrationTargetsWithLock(store.Root, selected)
		if matchErr != nil {
			return matchErr
		}
		if !matches {
			return errors.New("busy callback private intent lost selected B")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func RequireCompletedGroup(t *testing.T, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, active supervisorref.SupervisorRef) {
	t.Helper()
	successor := supervisorgeneration.InspectionGroup(store.RootID, active)
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), store, legacy, successor)
	if err != nil || !complete {
		t.Fatalf("callback migration did not complete original inspection edge: complete=%t err=%v", complete, err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || !migrated || head != successor {
		t.Fatalf("callback migration published wrong inspection head: migrated=%t head=%+v err=%v", migrated, head, err)
	}
	if pending, pendingErr := inspectiongroup.GroupMigrationPending(t.Context(), store); pendingErr != nil || pending {
		t.Fatalf("callback migration left a group proposal pending: pending=%t err=%v", pending, pendingErr)
	}
	RequireRetiredAlias(t, store.Root)
}
