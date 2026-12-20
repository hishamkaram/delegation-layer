package forget_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestResourceOperationAndForgetRecoveryRecords(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	operationID := journaltest.ID('c')
	operation := contract.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID,
		WorkspaceID: request.WorkspaceID, Kind: contract.OperationForget, Subject: journaltest.SubjectFor('d'),
		Deadline: time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), WorkerExecutable: "/bin/worker", WorkerSHA256: journaltest.SHA('e'),
		Supervisor: supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue-client", ClientSHA256: journaltest.SHA('g'), ResolvedConfigSHA256: journaltest.SHA('h'), Endpoint: "unix:/fixture/pueue.sock", ConfigPath: "/fixture/pueue.conf", ConfigDigest: journaltest.SHA('f'), ObservedVersion: "fixture"},
	}
	if err := resource.RecordOperation(t.Context(), operation); err != nil {
		t.Fatal(err)
	}
	if ids, err := resource.OperationIDs(t.Context()); err != nil || !slices.Equal(ids, []string{operationID}) {
		t.Fatalf("operation ids=%v err=%v", ids, err)
	}

	intent := forgetcontract.ForgetIntent{
		BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
		SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: operationID,
		Refs:      []forgetcontract.ForgetRef{{Ref: "refs/delegate/capture-" + operationID, ExpectedOID: strings.Repeat("f", 40)}},
		Artifacts: []forgetcontract.ForgetArtifact{{OperationID: operationID, Name: "patch", Length: 5, SHA256: taskdigest.ComputeSHA256([]byte("patch"))}},
	}
	if err := resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if got, err := resource.ForgetIntent(t.Context()); err != nil || len(got.Refs) != 1 || len(got.Artifacts) != 1 {
		t.Fatalf("intent=%+v err=%v", got, err)
	}
	if _, err := resource.Forgotten(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial forget reported terminal: %v", err)
	}
	if err := resource.RecordForgotten(t.Context(), journaltest.ID('g')); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong forget operation accepted: %v", err)
	}
	if _, err := resource.ForgetIntent(t.Context()); err != nil {
		t.Fatalf("intent disappeared after partial completion: %v", err)
	}
	if err := resource.RecordForgotten(t.Context(), operationID); err != nil {
		t.Fatal(err)
	}
	if got, err := resource.Forgotten(t.Context()); err != nil || got.OperationID != operationID {
		t.Fatalf("forgotten=%+v err=%v", got, err)
	}
	if err := resource.RecordForgotten(t.Context(), operationID); err != nil {
		t.Fatalf("matching forgotten replay failed: %v", err)
	}
}
