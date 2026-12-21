package taskprojection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/manageduse"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func SuccessorCapture(t *testing.T, project Project) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, template)
	resource, err := workspaceresource.EstablishResource(t.Context(), store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: strings.Repeat("e", 32), TaskID: strings.Repeat("1", 32),
		RequestSHA256: taskdigest.ComputeSHA256([]byte("admission")), SourceCwd: filepath.Join(t.TempDir(), "source"),
		Container: workspacecontainer.Path(store.Root, store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = resource.RecordSource(t.Context(), gitrepocontract.Source{Root: "/fixture/source", CommonDir: "/fixture/source/.git", GitDir: "/fixture/source/.git", RelativeCwd: ".", BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"}); err != nil {
		t.Fatal(err)
	}
	first := manageduse.Seed(t, store, template, resource, strings.Repeat("1", 32))
	firstCapture := strings.Repeat("3", 32)
	manageduse.Seal(t, resource, first, firstCapture)
	second := manageduse.Seed(t, store, template, resource, strings.Repeat("2", 32))
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	busy := commandcapture.Result{Response: controlresponse.New("status")}
	busy = project(store, first.Task, os.Environ(), busy)
	if busy.Response.Workspace == nil || busy.Response.Workspace.Capture == nil || busy.Response.Workspace.Capture.OperationID != firstCapture || busy.Response.Workspace.State != "busy" {
		t.Fatalf("first task status while a successor is admitted = %+v", busy.Response.Workspace)
	}
	manageduse.Seal(t, resource, second, strings.Repeat("4", 32))
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	later := commandcapture.Result{Response: controlresponse.New("collect")}
	later = project(store, first.Task, os.Environ(), later)
	if later.Response.Workspace == nil || later.Response.Workspace.Capture == nil || later.Response.Workspace.Capture.OperationID != firstCapture {
		t.Fatalf("first task collect adopted a successor capture: %+v", later.Response.Workspace)
	}
}
