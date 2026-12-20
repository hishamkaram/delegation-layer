package worker

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/gitabsence"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/worker/failure"
)

// A forget whose owned ref is a dangling symbolic ref is refused before any
// deletion: the ref and every listed artifact stay, and no terminal
// tombstone is published, whether native symref-verify accepts the name or
// refuses it as Git 2.52.0 and later do. Either way the refusal names the ref
// hidden.
func TestWorkspaceForgetRefusalOverDanglingRefKeepsEverything(t *testing.T) {
	for name, behavior := range map[string]gitabsence.DanglingRefBehavior{
		"accepting Git": gitabsence.AcceptsDanglingRef,
		"refusing Git":  gitabsence.RefusesDanglingRef,
	} {
		t.Run(name, func(t *testing.T) { requireForgetRefusalKeepsEverything(t, behavior) })
	}
}

func requireForgetRefusalKeepsEverything(t *testing.T, behavior gitabsence.DanglingRefBehavior) {
	t.Helper()
	store, resource := resourcefixture.NewFinalizeFixture(t)
	git := gitabsence.NewAffectedGit(t, behavior)
	source := git.InitRepository(t, "source")
	prefix := "refs/delegate/" + store.RootID + "/workspaces/" + resource.Request().WorkspaceID + "/"
	dangling, target := prefix+"capture-dangling", "refs/heads/deleted"
	git.Run(t, source.Root, "symbolic-ref", dangling, target)
	seedRemovedWorkspace(t, resource, source)

	operationID := strings.Repeat("a", 32)
	artifactData := []byte("output")
	artifact := forgetcontract.ForgetArtifact{OperationID: operationID, Name: "stdout", Length: int64(len(artifactData)), SHA256: taskdigest.ComputeSHA256(artifactData)}
	artifactPath := filepath.Join(workspaceoperation.ScratchPath(store.Root, operationID), artifact.Name)
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactPath, artifactData, 0o600); err != nil {
		t.Fatal(err)
	}
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("b", 32),
		Refs:        []forgetcontract.ForgetRef{{Ref: dangling, ExpectedOID: source.BaseOID}},
		Artifacts:   []forgetcontract.ForgetArtifact{artifact},
		BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	if err := resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}

	err := forgetManagedWorkspace(t.Context(), store, resource, git.Git)
	if !errors.Is(err, ownedrefcontract.ErrRefUnreadable) || !errors.Is(err, ownedrefcontract.ErrHiddenOwnedRef) {
		t.Fatalf("forget over a dangling owned ref = %v, want ErrRefUnreadable and ErrHiddenOwnedRef", err)
	}
	if reason := failure.Reason(workspace.OperationForget, err); reason != "workspace_ref_hidden" {
		t.Fatalf("forget over a dangling owned ref reason = %q, want workspace_ref_hidden", reason)
	}
	if _, err := resource.Forgotten(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("refused forget terminal record = %v, want absent", err)
	}
	if got := git.Run(t, source.Root, "symbolic-ref", "--no-recurse", dangling); got != target {
		t.Fatalf("dangling owned ref = %q, want preserved target %q", got, target)
	}
	if data, readErr := os.ReadFile(artifactPath); readErr != nil || !bytes.Equal(data, artifactData) {
		t.Fatalf("listed artifact after refused forget = %q, %v; want preserved", data, readErr)
	}
}

// A forget that fails before Git proves anything, because the recorded common
// directory was replaced or Git is gone, keeps the generic forget reason and
// names no recovery. The ref stays and nothing is forgotten.
func TestForgetUnsupportedFailuresKeepGenericReason(t *testing.T) {
	tests := map[string]struct {
		prepare func(*testing.T, *gitabsence.AffectedGit, gitrepocontract.Source)
		want    error
	}{
		"replaced common directory": {prepare: replaceCommonDirectory, want: workspace.ErrIdentity},
		"missing Git executable": {
			// A bare name absent from the isolated PATH, as when Git is
			// uninstalled after admission.
			prepare: func(_ *testing.T, git *gitabsence.AffectedGit, _ gitrepocontract.Source) {
				git.Git.Executable = "delegate-uninstalled-git"
			},
			want: exec.ErrNotFound,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			store, resource := resourcefixture.NewFinalizeFixture(t)
			git := gitabsence.NewAffectedGit(t, gitabsence.RefusesDanglingRef)
			source := git.InitRepository(t, "source")
			identity, err := wscheckout.DirectoryIdentity(source.CommonDir)
			if err != nil {
				t.Fatal(err)
			}
			source = source.WithCommonDirIdentity(identity)
			prefix := "refs/delegate/" + store.RootID + "/workspaces/" + resource.Request().WorkspaceID + "/"
			dangling := prefix + "capture-dangling"
			git.Run(t, source.Root, "symbolic-ref", dangling, "refs/heads/deleted")
			seedRemovedWorkspace(t, resource, source)
			recordForgetRefIntent(t, resource, forgetcontract.ForgetRef{Ref: dangling, ExpectedOID: source.BaseOID})
			test.prepare(t, &git, source)

			err = forgetManagedWorkspace(t.Context(), store, resource, git.Git)
			if !errors.Is(err, test.want) {
				t.Fatalf("forget = %v, want %v", err, test.want)
			}
			reason := failure.Reason(workspace.OperationForget, err)
			if reason != wsresult.ForgetFailedReason || wsresult.FailedOperationNextAction(reason) != "" {
				t.Fatalf("forget failure reason = %q with next action %q, want %q and none", reason, wsresult.FailedOperationNextAction(reason), wsresult.ForgetFailedReason)
			}
			if _, err = resource.Forgotten(t.Context()); !task.RecordAbsent(err) {
				t.Fatalf("failed forget terminal record = %v, want absent", err)
			}
		})
	}
}

// replaceCommonDirectory moves the recorded common directory aside and
// creates another repository at the same path.
func replaceCommonDirectory(t *testing.T, git *gitabsence.AffectedGit, source gitrepocontract.Source) {
	t.Helper()
	if err := os.Rename(source.CommonDir, source.CommonDir+".replaced"); err != nil {
		t.Fatal(err)
	}
	git.Run(t, source.Root, "init", "--quiet")
}

func recordForgetRefIntent(t *testing.T, resource *workspaceresource.Resource, ref forgetcontract.ForgetRef) {
	t.Helper()
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("b", 32),
		Refs: []forgetcontract.ForgetRef{ref}, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	if err := resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
}
