package workspacelist_test

import (
	"fmt"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacelist"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestWorkspaceListUsesBoundedSummaryPages(t *testing.T) {
	store, original := resourcefixture.NewResource(t)
	for index := 1; index <= 3; index++ {
		request := original.Request()
		request.WorkspaceID, request.TaskID = fmt.Sprintf("%032x", index), fmt.Sprintf("%032x", index+10)
		resource, err := workspaceresource.EstablishResource(t.Context(), store, request)
		if err != nil {
			t.Fatal(err)
		}
		if err = resource.Close(); err != nil {
			t.Fatal(err)
		}
	}
	first, firstCode, firstErr := workspacelist.Run(t.Context(), commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceLimit: 2}}, store, controlresponse.New("workspace"))
	if firstCode != 0 || firstErr != nil || len(first.Workspaces) != 2 || first.WorkspaceCursor != fmt.Sprintf("%032x", 2) {
		t.Fatalf("first summary page: %+v", first)
	}
	requireBoundedSummaries(t, first)
	second, secondCode, secondErr := workspacelist.Run(t.Context(), commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceLimit: 2, WorkspaceAfter: first.WorkspaceCursor}}, store, controlresponse.New("workspace"))
	if secondCode != 0 || secondErr != nil || len(second.Workspaces) != 2 || second.WorkspaceCursor != "" || second.Workspaces[0].ID != fmt.Sprintf("%032x", 3) {
		t.Fatalf("next summary page skipped or repeated resources: %+v", second)
	}
}

func requireBoundedSummaries(t *testing.T, first controlresponse.Envelope) {
	t.Helper()
	for _, summary := range first.Workspaces {
		if summary.Capture != nil || summary.Operation != nil || len(summary.Artifacts) != 0 {
			t.Fatalf("list included unbounded evidence: %+v", summary)
		}
	}
}

func TestWorkspaceListRejectsOversizedPages(t *testing.T) {
	store, _ := resourcefixture.NewResource(t)
	invalid, invalidCode, invalidErr := workspacelist.Run(t.Context(), commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceLimit: commandinput.DefaultWorkspacePageSize + 1}}, store, controlresponse.New("workspace"))
	if invalidCode != 2 {
		t.Fatalf("invalid page size: %+v (exit %d, %v)", invalid, invalidCode, invalidErr)
	}
}
