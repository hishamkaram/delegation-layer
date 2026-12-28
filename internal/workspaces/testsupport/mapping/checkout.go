package mapping

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func New(t *testing.T) (*workspaceresource.Resource, string) {
	t.Helper()
	store, original := resourcefixture.NewResource(t)
	sourceRoot := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "source")
	request := original.Request()
	request.WorkspaceID, request.TaskID = strings.Repeat("d", 32), strings.Repeat("e", 32)
	request.SourceCwd = filepath.Join(sourceRoot, "nested")
	return Register(t, store, request, sourceRoot)
}

// Register establishes request in the caller's store with a registered
// checkout, as finished provisioning leaves it. No Git command runs. It
// returns the execution directory of the checkout.
func Register(t *testing.T, store *taskdir.Store, request registrationcontract.ResourceRequest, sourceRoot string) (*workspaceresource.Resource, string) {
	t.Helper()
	relative, err := filepath.Rel(sourceRoot, request.SourceCwd)
	if err != nil {
		t.Fatal(err)
	}
	source := gitrepocontract.Source{Root: sourceRoot, CommonDir: filepath.Join(sourceRoot, ".git"), GitDir: filepath.Join(sourceRoot, ".git"), RelativeCwd: relative, BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"}
	if err = os.MkdirAll(request.SourceCwd, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(source.CommonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	resource, err := workspaceresource.EstablishResource(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = resource.RecordSource(t.Context(), source); err != nil {
		t.Fatalf("record source: %v", err)
	}
	anchor := filepath.Join(request.Container, request.WorkspaceID)
	if err = os.MkdirAll(anchor, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(store.Root, "workspaces", request.WorkspaceID), filepath.Join(anchor, ".delegate-workspace")); err != nil {
		t.Fatal(err)
	}
	anchorIdentity, err := workspacecheckout.DirectoryIdentity(anchor)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordAnchor(t.Context(), registrationcontract.AnchorRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, Path: anchor, Identity: anchorIdentity}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(anchor, "checkout")
	checkout := gitrepocontract.Checkout{Source: source, CheckoutPath: path, Workdir: filepath.Join(path, relative), AdminDir: filepath.Join(source.CommonDir, "worktrees", "fixture"), AdminBacklink: filepath.Join(source.CommonDir, "worktrees", "fixture")}
	if err = os.MkdirAll(checkout.Workdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCheckout(t.Context(), checkout); err != nil {
		t.Fatalf("record checkout: %v", err)
	}
	checkoutIdentity, err := workspacecheckout.DirectoryIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordRegistration(t.Context(), registrationcontract.Registration{
		SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID,
		SourceRoot: source.Root, CommonDir: source.CommonDir, GitDir: source.GitDir,
		AdminDir: checkout.AdminDir, AdminBacklink: checkout.AdminBacklink,
		CheckoutPath: path, CanonicalCwd: checkout.Workdir,
		RelativeCwd: source.RelativeCwd, BaseOID: source.BaseOID, ObjectFormat: source.ObjectFormat,
		BaseRef:           workspacecheckout.ManagedBaseRef(request.RootID, request.WorkspaceID),
		ContainerIdentity: anchorIdentity, CheckoutIdentity: checkoutIdentity,
	}); err != nil {
		t.Fatalf("record registration: %v", err)
	}
	return resource, checkout.Workdir
}
