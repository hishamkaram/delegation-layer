package inspectionid

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

// A workspace-bound request resolves its inspection journal through the
// resource reservation. The acting resolution proves the reservation, and a
// failed proof stays uncertain rather than an evidence fault; the report
// resolution issues no proof at all.
func TestInspectionOperationIdentityProofBoundary(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := taskdigest.ComputeSHA256([]byte("workspace admission intent"))
	resource, err := workspaceresource.EstablishResource(t.Context(), store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: strings.Repeat("e", 32), TaskID: request.TaskID,
		RequestSHA256: digest, SourceCwd: request.CanonicalCwd, Container: workspacecontainer.Path(store.Root, store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: digest})
	if closeErr := resource.Close(); err != nil || closeErr != nil {
		t.Fatal(errors.Join(err, closeErr))
	}
	request.Workspace = &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)}
	want, err := OperationID(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}

	fault := &prooffixture.DirectoryFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if id, reportErr := OperationReportID(t.Context(), store, request); reportErr != nil || id != want || fault.Proofs != 0 {
		t.Fatalf("report identity = %q, %v with %d proofs; want %q and no proof", id, reportErr, fault.Proofs, want)
	}
	id, actingErr := OperationID(t.Context(), store, request)
	prooffixture.RequireUncertainOnly(t, actingErr)
	if id != "" {
		t.Fatalf("acting identity over a failed proof = %q, %v; want uncertain durability, not an evidence fault", id, actingErr)
	}
	store.SetFaultInjector(nil)
	if id, actingErr := OperationID(t.Context(), store, request); actingErr != nil || id != want {
		t.Fatalf("acting identity retry = %q, %v; want %q", id, actingErr, want)
	}
}
