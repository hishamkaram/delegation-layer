package admission

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
)

func TestAwaitProvisionReturnsReleaseFaultWithoutPolling(t *testing.T) {
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, operationtest.PersistUnfinishedProvision, operationtest.HelperID)
	if fixture == nil {
		return
	}
	fault := operationtest.InjectOwnerUnlockFault(t, fixture.Store, operationtest.HelperID)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	_, err := awaitProvision(ctx, fixture.Store, fixture.Resource, operationtest.HelperID)
	operationtest.RequirePendingJoinedFault(t, "provision wait", err, fault)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("provision wait polled past the fault: %v", err)
	}
	if _, err = fixture.Resource.Registration(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("faulted provision changed registration: %v", err)
	}
}

// The bubble's clock advances only while every goroutine is durably blocked,
// so record I/O cannot consume the deadline; it expires in the observation
// wait, strictly between two polls.
func TestAwaitProvisionPendingOnlyWaitsForItsDeadline(t *testing.T) {
	const deadline = 250 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		fixture, _ := operationtest.OpenUnfinishedHelper(t, workspace.OperationProvision)
		ctx, cancel := context.WithTimeout(t.Context(), deadline)
		defer cancel()
		started := time.Now()
		_, err := awaitProvision(ctx, fixture.Store, fixture.Resource, operationtest.HelperID)
		if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, context.DeadlineExceeded) || !wspending.PendingError(err) {
			t.Fatalf("pending provision = %v, want pending at its deadline", err)
		}
		if elapsed := time.Since(started); elapsed != deadline {
			t.Fatalf("pending provision returned after %v, want exactly its %v deadline", elapsed, deadline)
		}
	})
}
