package manageduse

import (
	"strings"
	"testing"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

const CaptureID = "33333333333333333333333333333333"

// New binds a fresh task to its own reserved use of a managed
// workspace whose source is recorded. Callers seal the use's capture.
func New(t *testing.T) (*taskdir.Store, *workspaceresource.Resource, Use) {
	t.Helper()
	store, resource := resourcefixture.NewResource(t)
	return store, resource, InStore(t, store, resource)
}

// InStore borrows the Store and Resource to seed this task's use.
func InStore(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource) Use {
	t.Helper()
	template, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("f", 32), false, nil)
	t.Cleanup(func() {
		if closeErr := template.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err := resource.RecordSource(t.Context(), gitrepocontract.Source{Root: "/fixture/source", CommonDir: "/fixture/source/.git", GitDir: "/fixture/source/.git", RelativeCwd: ".", BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"}); err != nil {
		t.Fatal(err)
	}
	return Seed(t, store, template, resource, resource.Request().TaskID)
}
