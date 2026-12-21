package checkout_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func TestNativeSiblingProvisionFromDetachedLinkedSource(t *testing.T) {
	lineage := lineagefixture.New(t)
	parent := lineage.LinkedSource(t, filepath.Join(lineage.Container, strings.Repeat("a", 32), "checkout"))
	resource, registration := lineage.ProvisionedChild(t, parent)
	if registration.SourceRoot != parent || registration.CommonDir != filepath.Join(lineage.Main, ".git") {
		t.Fatalf("registration source = %s/%s, want linked parent and shared common directory", registration.SourceRoot, registration.CommonDir)
	}
	if registration.CheckoutPath != filepath.Join(lineage.Container, resource.Request().WorkspaceID, "checkout") {
		t.Fatalf("child checkout %s is not the exact sibling anchor", registration.CheckoutPath)
	}
	source, err := resource.Source(lineage.Scope.Context)
	if err != nil {
		t.Fatal(err)
	}
	if _, recorded := source.CommonDirIdentity(); !recorded {
		t.Fatal("new source did not pin the common-directory identity")
	}
	if status := lineage.GitIn(t, parent, "status", "--porcelain"); status != "" {
		t.Fatalf("provisioning modified the parent source checkout: %q", status)
	}
}

func TestNativeProvisionRejectsOwnedPlacementOverlaps(t *testing.T) {
	t.Run("self", func(t *testing.T) {
		lineage := lineagefixture.New(t)
		workspaceID := strings.Repeat("c", 32)
		source := lineage.LinkedSource(t, filepath.Join(lineage.Container, workspaceID))
		resource := lineage.ResourceWithID(t, lineage.Store, source, lineage.Container, workspaceID)
		assertOwnedPlacementRefused(t, lineage, resource, source)
		assertNoManagedMarker(t, source)
	})
	t.Run("ancestor", func(t *testing.T) {
		lineage := lineagefixture.New(t)
		nested := lineagefixture.OpenStore(t, filepath.Join(lineage.Main, "nested-state"))
		container := workspacecontainer.Path(nested.Root, nested.RootID)
		resource := lineage.Resource(t, nested, lineage.Main, container)
		if err := lineage.Action(t, nested, resource, workspace.OperationProvision); !errors.Is(err, workspace.ErrIdentity) {
			t.Fatalf("anchor inside the source checkout error = %v", err)
		}
		assertPathAbsent(t, container)
	})
	t.Run("symlink alias", func(t *testing.T) {
		lineage := lineagefixture.New(t)
		alias := filepath.Join(lineage.Root, "alias")
		if err := os.Symlink(lineage.Main, alias); err != nil {
			t.Fatal(err)
		}
		resource := lineage.Resource(t, lineage.Store, lineage.Main, filepath.Join(alias, "container"))
		assertOwnedPlacementRefused(t, lineage, resource, filepath.Join(lineage.Main, "container"))
	})
}

func assertOwnedPlacementRefused(t *testing.T, lineage lineagefixture.Repository, resource *workspaceresource.Resource, forbidden string) {
	t.Helper()
	if err := lineage.Action(t, lineage.Store, resource, workspace.OperationProvision); !errors.Is(err, workspace.ErrIdentity) {
		t.Fatalf("overlapping owned placement error = %v, want workspace identity refusal", err)
	}
	assertPathAbsent(t, filepath.Join(forbidden, "checkout"))
	if _, err := resource.Anchor(lineage.Scope.Context); !task.RecordAbsent(err) {
		t.Fatalf("refused placement recorded an anchor: %v", err)
	}
}

func assertPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused provisioning created %s: %v", path, err)
	}
}

func assertNoManagedMarker(t *testing.T, path string) {
	t.Helper()
	assertPathAbsent(t, filepath.Join(path, ".delegate-workspace"))
}

func TestNativeChildSurvivesTransientSourceRemoval(t *testing.T) {
	lineage := lineagefixture.New(t)
	parent := lineage.LinkedSource(t, filepath.Join(lineage.Container, strings.Repeat("a", 32), "checkout"))
	resource, registration := lineage.ProvisionedChild(t, parent)
	lineagefixture.Write(t, filepath.Join(registration.CheckoutPath, "child.txt"), "child edit\n")
	if err := os.RemoveAll(parent); err != nil {
		t.Fatal(err)
	}
	candidate := lineage.Capture(t, resource, lineagefixture.Subject("after source removal"))
	if candidate.BaseOID != registration.BaseOID {
		t.Fatalf("capture base %s, want original base %s", candidate.BaseOID, registration.BaseOID)
	}
	refs := lineage.OwnedRefs(t, resource)
	if !strings.Contains(refs, registration.BaseRef+" "+registration.BaseOID) || !strings.Contains(refs, candidate.SnapshotRef+" "+candidate.TreeOID) {
		t.Fatalf("child base pin or capture ref missing after source removal:\n%s", refs)
	}
	lineagefixture.ReleaseAndForget(t, lineage, resource)
	assertPathAbsent(t, registration.CheckoutPath)
	if refs = lineage.OwnedRefs(t, resource); refs != "" {
		t.Fatalf("forget left owned refs behind:\n%s", refs)
	}
}

func TestNativeChangedCommonDirectoryIsRefused(t *testing.T) {
	t.Run("pinned identity", func(t *testing.T) { assertChangedCommonDirectoryRefused(t, false) })
	t.Run("legacy source", func(t *testing.T) { assertChangedCommonDirectoryRefused(t, true) })
}

// A legacy source has no recorded inode; the child's own Git topology must
// still refuse a repository replaced at the same common-directory path.
func assertChangedCommonDirectoryRefused(t *testing.T, legacy bool) {
	t.Helper()
	lineage := lineagefixture.New(t)
	resource := lineage.Resource(t, lineage.Store, lineage.Main, lineage.Container)
	if legacy {
		source, err := lineage.Git.ResolveSource(lineage.Scope.Context, lineage.Main, "")
		if err == nil {
			err = resource.RecordSource(lineage.Scope.Context, source)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := lineage.Action(t, lineage.Store, resource, workspace.OperationProvision); err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(lineage.Main, ".git")
	if err := os.Rename(common, common+"-moved"); err != nil {
		t.Fatal(err)
	}
	lineage.GitIn(t, lineage.Main, "init", "--quiet")
	operation := lineage.CaptureOperation(t, resource, lineagefixture.Subject("changed common"))
	_, err := lineage.RunOperation(operation, os.Environ())
	if !errors.Is(err, workspace.ErrIdentity) && !errors.Is(err, gitrepocontract.ErrIdentityMismatch) {
		t.Fatalf("capture against a replaced common directory error = %v", err)
	}
	if _, err = resource.CaptureCandidate(lineage.Scope.Context, operation.Request().OperationID); !task.RecordAbsent(err) {
		t.Fatalf("refused capture recorded a candidate: %v", err)
	}
}

func TestNativeCaptureKeepsCumulativeBaseAndLeavesRealIndexAndHEAD(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	checkout := registration.CheckoutPath
	lineagefixture.Write(t, filepath.Join(checkout, "first.txt"), "first worker commit\n")
	lineage.GitIn(t, checkout, "add", "first.txt")
	lineage.Commit(t, checkout, "worker checkpoint one")
	lineagefixture.Write(t, filepath.Join(checkout, "second.txt"), "second worker commit\n")
	lineage.GitIn(t, checkout, "add", "second.txt")
	head := lineage.Commit(t, checkout, "worker checkpoint two")
	lineagefixture.Write(t, filepath.Join(checkout, "tracked.txt"), "dirty tracked edit\n")
	lineagefixture.Write(t, filepath.Join(checkout, "staged.txt"), "staged addition\n")
	lineage.GitIn(t, checkout, "add", "staged.txt")
	lineagefixture.Write(t, filepath.Join(checkout, "untracked.txt"), "untracked addition\n")
	if err := os.WriteFile(filepath.Join(checkout, "binary.bin"), []byte{0, 1, 2, 0, 255, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(checkout, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(registration.AdminDir, "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	candidate := lineage.Capture(t, resource, lineagefixture.Subject("cumulative"))
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(indexBefore, indexAfter) || lineage.GitIn(t, checkout, "rev-parse", "HEAD") != head {
		t.Fatalf("capture changed the real index or HEAD: %v", err)
	}
	if candidate.ObservedHEAD != head || candidate.BaseOID != registration.BaseOID || candidate.IndexSHA256 == "" {
		t.Fatalf("candidate = %+v, want worker HEAD over original base with index identity", candidate)
	}
	changes := lineage.GitIn(t, checkout, "diff", "--name-status", "--no-renames", candidate.BaseOID, candidate.TreeOID)
	for _, want := range []string{"A\tfirst.txt", "A\tsecond.txt", "M\ttracked.txt", "A\tstaged.txt", "A\tuntracked.txt", "A\tbinary.bin", "D\tremoved.txt"} {
		if !strings.Contains(changes, want) {
			t.Fatalf("cumulative capture lacks %q:\n%s", want, changes)
		}
	}
	patch, err := os.ReadFile(filepath.Join(workspaceoperation.ScratchPath(lineage.Store.Root, candidate.OperationID), "diff.patch"))
	if err != nil || !bytes.Contains(patch, []byte("GIT binary patch")) {
		t.Fatalf("cumulative patch lost binary content: %v", err)
	}
}
