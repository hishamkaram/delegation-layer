package operationtest

import (
	"errors"
	"testing"
	"time"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	"golang.org/x/sys/unix"
)

const (
	TeamDigestTaskID = "fedcba9876543210fedcba9876543210"
	HelperID         = "5555555555555555555555555555555a"
)

var ErrOwnerUnlock = errors.New("operation lifetime owner unlock failed")

// OwnerUnlockFault fails the first unlock of one operation's lifetime-owner
// lock. Recovering an unfinished helper without lifetime intent then returns
// the production error: ErrPending joined with this release fault by its
// deferred owner release. The failed unlock keeps the lock, so later calls in
// this process observe a busy owner, which is pure pending.
type OwnerUnlockFault struct {
	faultfixture.BaseFaultInjector
	path    string
	Fired   bool
	Unlocks int
}

func (f *OwnerUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (f *OwnerUnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *OwnerUnlockFault) OnFlock(path string, operation int) error {
	if path == f.path && operation == unix.LOCK_UN {
		f.Unlocks++
		if !f.Fired {
			f.Fired = true
			return ErrOwnerUnlock
		}
	}
	return nil
}

func InjectOwnerUnlockFault(t *testing.T, store *taskdir.Store, operationID string) *OwnerUnlockFault {
	t.Helper()
	fault := &OwnerUnlockFault{path: operationfiles.OperationDirectory(store, operationID) + "/.lifetime-owner.lock"}
	SetStoreFault(t, store, fault)
	return fault
}

// RequirePendingJoinedFault asserts the whole production error: the pending
// marker joined with the fired release fault, which keeps it non-pending.
func RequirePendingJoinedFault(t *testing.T, label string, err error, fault *OwnerUnlockFault) {
	t.Helper()
	if !fault.Fired || !errors.Is(err, workspace.ErrPending) || !errors.Is(err, ErrOwnerUnlock) || wspending.PendingError(err) {
		t.Fatalf("%s = %v (fired %t); want pending joined with the release fault", label, err, fault.Fired)
	}
}

func CloseHelper(t *testing.T, operation *workspaceoperation.Operation) {
	t.Helper()
	if err := operation.Close(); err != nil {
		t.Fatal(err)
	}
}

// PersistUnfinishedVerification persists an unexpired verification helper
// without lifetime intent.
func PersistUnfinishedVerification(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	CloseHelper(t, OpenWorkspaceHelper(t, fixture, HelperID, workspace.OperationVerify, VerificationSubject(HelperID), time.Now().Add(time.Hour)))
}

// PersistUnfinishedProvision persists an unexpired provision helper without
// lifetime intent.
func PersistUnfinishedProvision(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	CloseHelper(t, OpenWorkspaceHelper(t, fixture, HelperID, workspace.OperationProvision, VerificationSubject(HelperID), time.Now().Add(time.Hour)))
}

func SetStoreFault(t *testing.T, store *taskdir.Store, fault taskdir.FaultInjector) {
	t.Helper()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
}

// OpenWorkspaceHelper opens a helper of the fixture workspace bound to
// subject. Without lifetime intent it is pending until its deadline, then
// its closure seals the unlaunched fence.
func OpenWorkspaceHelper(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID, kind string, subject usecontract.Subject, deadline time.Time) *workspaceoperation.Operation {
	t.Helper()
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, operationID, kind, subject)
	request.Deadline = deadline.UTC().Format(time.RFC3339Nano)
	if kind == workspace.OperationVerify {
		request.Arguments = []string{"/usr/bin/true"}
	}
	return recoveryfixture.OpenSelectionOperation(t, fixture, request)
}

func VerificationSubject(operationID string) usecontract.Subject {
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: taskdigest.ComputeSHA256([]byte("verification " + operationID))}
}

// OpenUnfinishedHelper persists a helper without lifetime intent for recovery.
func OpenUnfinishedHelper(t *testing.T, kind string) (*recoveryfixture.RecoveryFixture, *workspaceoperation.Operation) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	operation := OpenWorkspaceHelper(t, fixture, HelperID, kind, VerificationSubject(HelperID), time.Now().Add(time.Hour))
	return fixture, operation
}
