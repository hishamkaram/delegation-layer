package workspaceread_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacelist"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	journalentries "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/entries"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

// recordProofRefusal fails every record-directory barrier, the proof a
// transaction issues for what it verified. Opening a lock keeps its own
// barriers, which are not routed here.
type recordProofRefusal struct {
	faultfixture.BaseFaultInjector
	refused int
}

func (r *recordProofRefusal) OnDirBarrier(string) error {
	r.refused++
	return errors.New("injected record proof failure")
}

func (r *recordProofRefusal) OnParentDirBarrier(string) error {
	r.refused++
	return errors.New("injected record proof failure")
}

// A workspace listing and a plain workspace read report current state, so
// neither proves a record nor fails when such a proof would.
func TestWorkspaceListAndReadProveNothing(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	id := resource.Request().WorkspaceID
	refusal := &recordProofRefusal{}
	store.SetFaultInjector(refusal)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	listed, listedCode, listedErr := workspacelist.Run(t.Context(), commandinput.Values{}, store, controlresponse.New("workspace"))
	if listedCode != 0 || listedErr != nil || len(listed.Workspaces) != 1 || refusal.refused != 0 {
		t.Fatalf("listing = %+v after %d refused proofs; want one workspace and no proof", listed, refusal.refused)
	}
	var view nativeread.Response
	if err := workspaceread.One(t.Context(), store, taskread.CatalogRequest{ID: id}, &view); err != nil || view.Workspace == nil || view.Workspace.ID != id || refusal.refused != 0 {
		t.Fatalf("workspace read = %+v, %v after %d refused proofs; want the description and no proof", view.Workspace, err, refusal.refused)
	}
}

// Reading a workspace with an operation ID is a report too: an expired helper
// that never launched is described as pending, with no proof and no fence.
// Fencing it belongs to the acting workspace commands.
func TestWorkspaceOperationReadSettlesNothing(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	operationID := strings.Repeat("e", 32)
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, operationID, workspace.OperationVerify,
		usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operationID, SHA256: taskdigest.ComputeSHA256([]byte("verification " + operationID))})
	request.Deadline = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	request.Arguments = []string{"/usr/bin/true"}
	recoveryfixture.OpenSelectionOperation(t, fixture, request)
	journal := operationfiles.OperationDirectory(fixture.Store, operationID)
	before := journalentries.Names(t, journal)
	refusal := &recordProofRefusal{}
	fixture.Store.SetFaultInjector(refusal)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })

	var view nativeread.Response
	err := workspaceread.One(t.Context(), fixture.Store, taskread.CatalogRequest{ID: fixture.Resource.Request().WorkspaceID, OperationID: operationID}, &view)
	if err != nil || view.Workspace == nil || view.Workspace.NextAction != "watch_workspace" || refusal.refused != 0 {
		t.Fatalf("operation read = %+v, %v after %d refused proofs; want the pending operation and no proof", view.Workspace, err, refusal.refused)
	}
	if after := journalentries.Names(t, journal); !slices.Equal(after, before) {
		t.Fatalf("operation read changed the journal from %v to %v; want no fence or lock", before, after)
	}
}
