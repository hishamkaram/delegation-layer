package verificationfixture

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// Expire opens a verification helper of the fixture workspace
// that holds the workspace's use, whose native intent exists and whose
// deadline has passed: an acting description would fence it, be refused, and
// recover its native closure.
func Expire(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) {
	t.Helper()
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, operationID, workspace.OperationVerify,
		usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: taskdigest.ComputeSHA256([]byte("verification " + operationID))})
	request.Deadline = time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	request.Arguments = []string{"/usr/bin/true"}
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	if _, err := fixture.Resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: operation.Digest()}); err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pg:" + operationID, BootID: boot, Deadline: operation.Deadline()})
	if err = errors.Join(err, owner.Release()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(operation.Deadline()) + 10*time.Millisecond)
}
