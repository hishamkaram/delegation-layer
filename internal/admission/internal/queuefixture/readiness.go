package queuefixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorsubmission "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RequireReady(t *testing.T, store *taskdir.Store, supervisor *pueue.Client, ctx context.Context) {
	t.Helper()
	complete, completeErr := generationhistory.Complete(store.Root, supervisor.Binding())
	if completeErr != nil || !complete {
		migration, migrationErr := generationhistory.Pending(store.Root)
		recovery, recoveryErr := recoveryalias.Present(store.Root)
		bootstrap, bootstrapErr := pueue.PrivateBootstrapPending(store.Root)
		daemon, daemonErr := bindingrecord.DaemonPresent(store.Root)
		entries, readErr := os.ReadDir(filepath.Join(store.Root, ".supervisor"))
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("private generation incomplete: complete=%t err=%v migration=%t/%v recovery=%t/%v bootstrap=%t/%v daemon=%t/%v files=%v read=%v binding=%+v runtime=%+v", complete, completeErr, migration, migrationErr, recovery, recoveryErr, bootstrap, bootstrapErr, daemon, daemonErr, names, readErr, supervisor.Binding(), supervisor.RuntimeBinding())
	}
	recorded, recordErr := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, supervisor.Binding())
	if recordErr != nil || !recorded {
		t.Fatalf("private scheduling unrecorded: recorded=%t err=%v binding=%+v runtime=%+v", recorded, recordErr, supervisor.Binding(), supervisor.RuntimeBinding())
	}
	if _, gateErr := supervisorsubmission.SubmissionGate(store.Root)(ctx, supervisor.Binding()); gateErr != nil {
		t.Fatalf("submission gate: %v", gateErr)
	}
}
