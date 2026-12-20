package inspectionstate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func Seed(t *testing.T, ctx context.Context, f *nativecli.Fixture, prior supervisorref.SupervisorRef) {
	t.Helper()
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if present, _, headErr := inspectiongroup.GroupHeadMatchesBinding(ctx, store, prior); headErr != nil || present {
		t.Fatalf("historical fixture would overwrite an inspection head: present=%t err=%v", present, headErr)
	}
	control, err := store.OpenInspectionGroupContext(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	_, putErr := control.PutContext(ctx, "request.json", supervisorgeneration.InspectionGroup(store.RootID, prior))
	if err = errors.Join(putErr, control.Close()); err != nil {
		t.Fatal(err)
	}
}

func Establish(t *testing.T, ctx context.Context, f *nativecli.Fixture, binding supervisorref.SupervisorRef) {
	t.Helper()
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	client := gatewayInspectionClient(t, f, binding)
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = supervisorgroup.EnsureInspectionGroupWithMigrationContext(ctx, store, client, pueue.DefaultObservationTimeout, false); err != nil {
		t.Fatalf("initial inspection group was not established through its owner: %v", err)
	}
	if present, matches, headErr := inspectiongroup.GroupHeadMatchesBinding(ctx, store, binding); headErr != nil || !present || !matches {
		t.Fatalf("initial inspection group is not valid for the predecessor: present=%t matches=%t err=%v", present, matches, headErr)
	}
	if pending, pendingErr := inspectiongroup.GroupMigrationPending(ctx, store); pendingErr != nil || pending {
		t.Fatalf("initial inspection group already requires migration: pending=%t err=%v", pending, pendingErr)
	}
}

func gatewayInspectionClient(t *testing.T, f *nativecli.Fixture, binding supervisorref.SupervisorRef) *pueue.Client {
	t.Helper()
	client, err := pueue.NewClient(binding, pueue.Options{
		Environment: f.Environment(), ObservationTimeout: pueue.DefaultObservationTimeout,
		ControlOwnerExecutable: filepath.Join(f.Bin(), "delegate-run"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func AssertReady(t *testing.T, ctx context.Context, f *nativecli.Fixture, prior, current supervisorref.SupervisorRef) {
	t.Helper()
	assertGatewayInspectionStatusReady(t, ctx, f)
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if present, matches, headErr := inspectiongroup.GroupHeadMatchesBinding(ctx, store, current); headErr != nil || !present || !matches {
		t.Errorf("completed Gateway upgrade left a stale inspection head: present=%t matches=%t err=%v", present, matches, headErr)
	}
	client := gatewayInspectionClient(t, f, current)
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	before := History(t, f)
	continuationErr := pueue.WithExistingBootstrapLockContext(ctx, f.Root(), func(locked context.Context) error {
		ready, validateErr := supervisorcontinuation.RevalidateContinuationSuccessor(locked, f.Root(), prior, func(openContext context.Context, root string) (*taskdir.Store, error) {
			return taskdir.OpenExistingStoreMetadataContext(openContext, root, predicate.Default())
		})
		if validateErr == nil && !supervisorref.SameSupervisorIdentity(ready, current) {
			return taskfault.ErrIdentityMismatch
		}
		return validateErr
	})
	if continuationErr != nil {
		causeassert.CheckAbsent(t, "continuation validation after Gateway upgrade", continuationErr, grouprecord.ErrGroupMigrationRequired)
		t.Errorf("completed Gateway upgrade still refuses continuation validation: %v", continuationErr)
	}
	if serialErr := supervisorgroup.EnsureInspectionGroupWithMigrationContext(ctx, store, client, pueue.DefaultObservationTimeout, false); serialErr != nil {
		causeassert.CheckAbsent(t, "serial inspection after Gateway upgrade", serialErr, grouprecord.ErrGroupMigrationRequired)
		t.Errorf("completed Gateway upgrade still refuses serial inspection: %v", serialErr)
	}
	if !bytes.Equal(before, History(t, f)) {
		t.Error("inspection validation rewrote private upgrade history")
	}
	if ids, idsErr := store.TaskIDs(ctx); idsErr != nil || len(ids) != 0 {
		t.Errorf("inspection maintenance fabricated task/outcome records: count=%d err=%v", len(ids), idsErr)
	}
}

func assertGatewayInspectionStatusReady(t *testing.T, ctx context.Context, f *nativecli.Fixture) {
	t.Helper()
	status, code, statusErr := f.Command(ctx, "status")
	if statusErr != nil || code != 0 || status.SupervisorControl == nil {
		t.Fatalf("post-upgrade public status unavailable: exit=%d err=%v", code, statusErr)
	}
	if status.SupervisorControl.NextAction == "run_supervisor_migrate" {
		t.Errorf("completed Gateway upgrade left public inspection migration advice: state=%s next=%s", status.SupervisorControl.State, status.SupervisorControl.NextAction)
	}
}

func History(t *testing.T, f *nativecli.Fixture) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.Root(), ".supervisor", "migration-history.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
