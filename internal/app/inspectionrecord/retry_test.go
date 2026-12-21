package inspectionrecord_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionreplay"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	generationfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacerecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

type admissionInspectionTestFixture struct {
	store    *taskdir.Store
	resource *workspaceresource.Resource
	request  taskspec.TaskRecord
	subject  usecontract.Subject
	binding  inspectioncontract.Binding
}

func newAdmissionInspectionTestFixture(t *testing.T) admissionInspectionTestFixture {
	t.Helper()
	store, resource := resourcefixture.NewResource(t)
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	request := inspectionfixture.NewInspectionRequest(t, store)
	request.TaskID = resource.Request().TaskID
	_, runtime := generationfixture.WriteUpgradeGeneration(t, store)
	digest := taskdigest.ComputeSHA256([]byte("attempt worker"))
	return admissionInspectionTestFixture{
		store: store, resource: resource, request: request,
		subject: usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: resource.Request().RequestSHA256},
		binding: inspectioncontract.Binding{
			DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
			HelperExecutable: "/fixture/helper", HelperSHA256: digest, WorkerExecutable: "/fixture/worker", WorkerSHA256: digest,
			RunnerOwnership: metarecord.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
			Supervisor: runtime,
		},
	}
}

func openTestAdmissionAttempt(t *testing.T, fixture admissionInspectionTestFixture, reservation usecontract.Reservation, created time.Time) (*inspectionop.Operation, taskspec.TaskRecord) {
	t.Helper()
	request := fixture.request
	request.Workspace = &taskworkspace.WorkspaceBinding{
		ID: fixture.resource.Request().WorkspaceID, Reservation: reservation.Sequence,
		RequestSHA256: fixture.subject.SHA256, BudgetNanos: int64(time.Minute),
	}
	operation, err := inspectionreplay.CreateAdmissionInspectionOperationContext(t.Context(), fixture.store, request, fixture.binding, created)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation, request
}

func TestWorkspaceAdmissionRetryResolvesFreshInspectionWithoutRevivingOldWorker(t *testing.T) {
	fixture := newAdmissionInspectionTestFixture(t)
	first, err := fixture.resource.Reserve(t.Context(), fixture.subject)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-2 * inspectioncontract.AdmissionTimeout)
	old, _ := openTestAdmissionAttempt(t, fixture, first, created)
	if err = workspacerecovery.AdmissionInspectionClosed(t.Context(), fixture.store, fixture.resource, first, inspectionlifetime.RecoverInspectionLifetime); err != nil {
		t.Fatal(err)
	}
	if err = fixture.resource.RecordAdmissionAborted(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	next, err := fixture.resource.Reserve(t.Context(), fixture.subject)
	if err != nil {
		t.Fatal(err)
	}
	current, request := openTestAdmissionAttempt(t, fixture, next, time.Now())
	if current.Request().IdentityID() == old.Request().IdentityID() || current.Expired(time.Now()) || !old.Expired(time.Now()) {
		t.Fatal("new admission reused the closed inspection or renewed its deadline")
	}
	assertAdmissionAttemptConsumers(t, fixture.store, current, request)
	if _, err = old.ClaimStartContext(t.Context(), created.Add(time.Millisecond)); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("new admission revived old worker launch authority: %v", err)
	}
	if _, err = fixture.store.OpenTask(request.TaskID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection recovery fabricated an ordinary task: %v", err)
	}
}

func assertAdmissionAttemptConsumers(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation, request taskspec.TaskRecord) {
	t.Helper()
	loaded, err := inspectionid.LoadInspectionOperationContext(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Digest() != operation.Digest() || loaded.Request().TaskID != request.TaskID {
		t.Fatal("logical-task consumer opened another inspection attempt")
	}
	if err = loaded.Close(); err != nil {
		t.Fatal(err)
	}
	worker, err := inspectionrecord.Load(store, operation.Request().IdentityID())
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Close(); err != nil {
		t.Fatal(err)
	}
}
