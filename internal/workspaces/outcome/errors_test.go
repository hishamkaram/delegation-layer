package outcome

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

const checkpointReceiptRecord = "checkpoint-receipt.json"

var errInjectedRecordFault = errors.New("injected record fault")

func persistManagedCheckpoint(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	operationtest.CloseHelper(t, checkpointtest.NewReservedIn(t, fixture).Operation)
}

func requireDescribedPending(t *testing.T, err error, response wsdescription.Description) {
	t.Helper()
	if err != nil || response.NextAction != "watch_workspace" {
		t.Fatalf("described pending operation = %v, next %q; want watch guidance", err, response.NextAction)
	}
}

func requireNoWatchGuidance(t *testing.T, response wsdescription.Description) {
	t.Helper()
	if response.NextAction != "" {
		t.Fatalf("faulted description kept watch guidance %q", response.NextAction)
	}
}

func describeFixtureOperation(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) (wsdescription.Description, error) {
	t.Helper()
	var response wsdescription.Description
	err := DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &response)
	return response, err
}

func TestDescribeOperationKeepsGenericFaultJoinedWithPending(t *testing.T) {
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, operationtest.PersistUnfinishedVerification, operationtest.HelperID)
	if fixture == nil {
		return
	}
	fault := operationtest.InjectOwnerUnlockFault(t, fixture.Store, operationtest.HelperID)
	response, err := describeFixtureOperation(t, fixture, operationtest.HelperID)
	operationtest.RequirePendingJoinedFault(t, "described operation", err, fault)
	requireNoWatchGuidance(t, response)
	// The failed release retained the owner: a later description is busy.
	response, err = describeFixtureOperation(t, fixture, operationtest.HelperID)
	requireDescribedPending(t, err, response)
}

func TestDescribeOperationGenericControls(t *testing.T) {
	t.Run("pending only", func(t *testing.T) {
		fixture := recoveryfixture.NewRecoveryFixture(t)
		operationtest.OpenWorkspaceHelper(t, fixture, operationtest.HelperID, workspace.OperationVerify, operationtest.VerificationSubject(operationtest.HelperID), time.Now().Add(time.Hour))
		response, err := describeFixtureOperation(t, fixture, operationtest.HelperID)
		requireDescribedPending(t, err, response)
	})
	t.Run("bare fence fault", func(t *testing.T) {
		fixture := recoveryfixture.NewRecoveryFixture(t)
		operationtest.OpenWorkspaceHelper(t, fixture, operationtest.HelperID, workspace.OperationVerify, operationtest.VerificationSubject(operationtest.HelperID), time.Now().Add(-time.Second))
		operationtest.SetStoreFault(t, fixture.Store, &operationtest.LinkedRecordFault{Name: controlpath.UnlaunchedName, Err: errInjectedRecordFault})
		response, err := describeFixtureOperation(t, fixture, operationtest.HelperID)
		if !errors.Is(err, errInjectedRecordFault) || wspending.PendingError(err) {
			t.Fatalf("fence fault = %v, want it whole", err)
		}
		requireNoWatchGuidance(t, response)
	})
}

func TestDescribeOperationKeepsCheckpointFaultJoinedWithPending(t *testing.T) {
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, persistManagedCheckpoint, checkpointtest.ReservedID)
	if fixture == nil {
		return
	}
	fault := operationtest.InjectOwnerUnlockFault(t, fixture.Store, checkpointtest.ReservedID)
	response, err := describeFixtureOperation(t, fixture, checkpointtest.ReservedID)
	operationtest.RequirePendingJoinedFault(t, "described checkpoint", err, fault)
	requireNoWatchGuidance(t, response)
}

func TestDescribeOperationCheckpointControls(t *testing.T) {
	cases := map[string]struct {
		closed bool
		fault  *operationtest.LinkedRecordFault
	}{
		"receipt cleanup fault": {true, &operationtest.LinkedRecordFault{Name: checkpointReceiptRecord, Err: errInjectedRecordFault}},
		"pending only":          {false, nil},
		"clean":                 {true, nil},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			checkpoint := checkpointtest.NewReserved(t)
			fixture, operation := checkpoint.Recovery, checkpoint.Operation
			if test.closed {
				checkpointtest.CloseLifetime(t, fixture.Store, operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, operation, &checkpoint.Target) })
			}
			if test.fault != nil {
				operationtest.SetStoreFault(t, fixture.Store, test.fault)
			}
			response, err := describeFixtureOperation(t, fixture, operation.Request().OperationID)
			switch {
			case test.fault != nil:
				if !errors.Is(err, errInjectedRecordFault) || wspending.PendingError(err) {
					t.Fatalf("receipt cleanup fault = %v, want it whole", err)
				}
				requireNoWatchGuidance(t, response)
			case !test.closed:
				requireDescribedPending(t, err, response)
			case err != nil || response.NextAction != "" || response.ReasonCode != "" || response.Operation != nil:
				t.Fatalf("clean checkpoint description = %+v, %v", response, err)
			}
		})
	}
}
