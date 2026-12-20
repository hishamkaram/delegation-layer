package outcome

import (
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// storeTree names every entry under root with its size, so a write, a lock
// creation or a new record shows as a difference.
func storeTree(t *testing.T, root string) map[string]int64 {
	t.Helper()
	tree := make(map[string]int64)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		tree[relative] = info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// A report of an operation settles nothing. An expired helper that never
// launched is only fenced by an acting caller, and a closed checkpoint is
// only qualified by one: the report describes both as pending, issues no
// barrier and leaves the store unchanged. The acting description of the same
// operation still settles it, which the changed store shows.
func TestDescribeOperationReportSettlesNothing(t *testing.T) {
	t.Run("expired unlaunched helper", func(t *testing.T) {
		fixture := recoveryfixture.NewRecoveryFixture(t)
		operationtest.OpenWorkspaceHelper(t, fixture, operationtest.HelperID, workspace.OperationVerify, operationtest.VerificationSubject(operationtest.HelperID), time.Now().Add(-time.Second))
		acting := requireReportSettlesNothing(t, fixture, operationtest.HelperID)
		if !errors.Is(acting, lifetimerecord.ErrLifetimeUnlaunched) {
			t.Fatalf("acting description = %v; want the helper fenced as unlaunched", acting)
		}
	})
	t.Run("closed unqualified checkpoint", func(t *testing.T) {
		checkpoint := checkpointtest.NewReserved(t)
		checkpointtest.CloseLifetime(t, checkpoint.Recovery.Store, checkpoint.Operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, checkpoint.Operation, &checkpoint.Target) })
		acting := requireReportSettlesNothing(t, checkpoint.Recovery, checkpoint.Operation.Request().OperationID)
		if _, err := checkpoint.Operation.CheckpointReceipt(t.Context()); acting != nil || err != nil {
			t.Fatalf("acting description = %v, receipt %v; want the checkpoint qualified", acting, err)
		}
	})
}

// requireReportSettlesNothing returns the acting description's error after
// checking that only the acting description changed the store.
func requireReportSettlesNothing(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) error {
	t.Helper()
	before := storeTree(t, fixture.Store.Root)
	probe := &operationtest.BarrierProbe{}
	fixture.Store.SetFaultInjector(probe)
	var report wsdescription.Description
	err := wsdescription.DescribeOperationReport(t.Context(), fixture.Store, fixture.Resource, operationID, &report)
	fixture.Store.SetFaultInjector(nil)
	requireDescribedPending(t, err, report)
	probe.RequireNone(t, "operation report")
	if after := storeTree(t, fixture.Store.Root); !maps.Equal(before, after) {
		t.Fatalf("operation report changed the store from %v to %v", before, after)
	}

	var acting wsdescription.Description
	err = DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &acting)
	if after := storeTree(t, fixture.Store.Root); maps.Equal(before, after) {
		t.Fatal("acting description settled nothing; the fixture does not need settlement")
	}
	return err
}
