package checkpoint

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

// checkpointInventory holds a qualified checkpoint, an expired pending one, a
// removal attempt, the fixture's capture operation and a bare directory.
func checkpointInventory(t *testing.T) (*taskdir.Store, *workspaceoperation.Operation, *workspaceoperation.Operation) {
	t.Helper()
	store := checkpointtest.NewStore(t)
	qualified := checkpointtest.QualifiedOrdinary(t, store, true)
	pending := checkpointtest.OpenOrdinary(t, store, strings.Repeat("4", 32), time.Now().Add(-time.Second))
	checkpointtest.OpenRemoval(t, store, qualified, strings.Repeat("2", 32), time.Now().Add(time.Hour))
	operationfiles.MakeBareOperationDirectory(t, store, strings.Repeat("3", 32))
	return store, qualified, pending
}

// listOne reads the single-item page after the cursor.
func listOne(t *testing.T, store *taskdir.Store, after string) (CheckpointDescription, string) {
	t.Helper()
	page, cursor, err := ListCheckpoints(t.Context(), store, after, 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("page after %q = %+v, cursor %q, %v", after, page, cursor, err)
	}
	return page[0], cursor
}

func TestListCheckpointsReadsMetadataOnlyInPages(t *testing.T) {
	store, qualified, pending := checkpointInventory(t)
	first, cursor := listOne(t, store, "")
	if cursor != qualified.Request().OperationID {
		t.Fatalf("first page cursor = %q", cursor)
	}
	if first.State != checkpointcontract.CheckpointCheckpointed || !first.Usable || first.Selection != workspace.CheckpointOrdinary || first.SnapshotRef == "" {
		t.Fatalf("qualified checkpoint summary = %+v", first)
	}
	second, cursor := listOne(t, store, cursor)
	if cursor != "" || second.ID != pending.Request().OperationID || second.State != CheckpointPending || second.Usable {
		t.Fatalf("second page = %+v, cursor %q", second, cursor)
	}
	_, err := pending.ReadLifetimeUnlaunchedContext(t.Context())
	if !task.RecordAbsent(err) {
		t.Fatalf("list fenced an expired checkpoint: %v", err)
	}
	if _, err = pending.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("list qualified a checkpoint: %v", err)
	}
	if _, _, err = ListCheckpoints(t.Context(), store, "", 0); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("empty page limit = %v", err)
	}
}

func TestListCheckpointsFaultsEveryLoadErrorAfterPresence(t *testing.T) {
	cases := map[string]func(*testing.T, *taskdir.Store, string){
		"malformed request": func(t *testing.T, store *taskdir.Store, id string) {
			operationfiles.WriteOperationFile(t, store, id, "request.json", []byte("{"))
		},
		"missing lock": func(t *testing.T, store *taskdir.Store, id string) {
			operationfiles.RemoveOperationFile(t, store, id, ".operation.lock")
		},
		"identity mismatch": func(t *testing.T, store *taskdir.Store, id string) {
			request := checkpointfixture.CheckpointOperationRequest(store, strings.Repeat("6", 32), workspace.OperationCapture, strings.Repeat("b", 32),
				usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("c", 32), SHA256: taskdigest.ComputeSHA256([]byte("subject"))}, nil, time.Now().Add(time.Hour))
			data, err := controlrecord.MarshalCanonical(request)
			if err != nil {
				t.Fatal(err)
			}
			operationfiles.WriteOperationFile(t, store, id, "request.json", data)
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			store, _, _ := checkpointInventory(t)
			id := strings.Repeat("5", 32)
			if err := checkpointtest.OpenOrdinary(t, store, id, time.Now().Add(time.Hour)).Close(); err != nil {
				t.Fatal(err)
			}
			corrupt(t, store, id)
			if page, _, err := ListCheckpoints(t.Context(), store, "", 10); err == nil {
				t.Fatalf("list skipped a present but unloadable request: %+v", page)
			}
		})
	}
}

func TestListCheckpointsRejectsForgedCreationIntent(t *testing.T) {
	store, _, _ := checkpointInventory(t)
	selection := checkpointtest.OrdinarySelection()
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("9", 32), SHA256: taskdigest.ComputeSHA256([]byte("forged"))}
	request := checkpointfixture.CheckpointOperationRequest(store, strings.Repeat("5", 32), workspace.OperationCheckpoint, "", subject, &selection, time.Now().Add(time.Hour))
	checkpointfixture.OpenCheckpointOperation(t, store, request)
	if _, _, err := ListCheckpoints(t.Context(), store, "", 10); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("forged creation intent = %v, want identity mismatch", err)
	}
}
