package workspacecommand_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/forgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacecheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/gitabsence"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
)

const (
	// Public diagnostic causes of a refused forget; each names a different
	// operator recovery.
	hiddenOwnedRefCause  = "an inventory-missing owned ref name exists in Git ref storage"
	bulkUnprovableCause  = "native Git accepted a dangling symbolic ref as absent"
	forgetRefusalPrefix  = "refs/delegate/root/workspaces/one/"
	forgetRefusalOpID    = "9a9a9a9a9a9a9a9a9a9a9a9a9a9a9a9a"
	largeForgetRefsCount = 24
)

// forgetStatus is the public outcome of one workspace status command.
type forgetStatus struct {
	code     int
	response controlresponse.Envelope
	stdout   string
}

// A forget that Git refuses is reported by workspace status as the failed
// forget operation, with a reason and next action naming its recovery and a
// retained error.txt diagnostic whose returned path alone reads the cause.
func TestWorkspaceForgetRefusalPublicOutcome(t *testing.T) {
	tests := map[string]struct {
		git            gitabsence.DanglingRefBehavior
		cause          func(*testing.T, gitabsence.AffectedGit) error
		reason, action string
		diagnostic     []string
		notPresent     string
	}{
		"dangling owned symbolic ref": {
			git: gitabsence.AcceptsDanglingRef, cause: danglingForgetCause, reason: workspaceresult.RefHiddenReason, action: "inspect_owned_ref",
			diagnostic: []string{hiddenOwnedRefCause}, notPresent: bulkUnprovableCause,
		},
		"dangling owned symbolic ref refused by fixed Git": {
			git: gitabsence.RefusesDanglingRef, cause: danglingForgetCause, reason: workspaceresult.RefHiddenReason, action: "inspect_owned_ref",
			diagnostic: []string{hiddenOwnedRefCause, "dangling symref already exists"}, notPresent: bulkUnprovableCause,
		},
		"bulk reftable unprovable": {
			git: gitabsence.AcceptsDanglingRef, cause: bulkReftableForgetCause, reason: workspaceresult.RefAbsenceUnprovableReason, action: "upgrade_git",
			diagnostic: []string{bulkUnprovableCause}, notPresent: hiddenOwnedRefCause,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			controlRoot := t.TempDir()
			t.Setenv("TMPDIR", controlRoot)
			cause := test.cause(t, gitabsence.NewAffectedGit(t, test.git))
			if !errors.Is(cause, ownedrefcontract.ErrRefUnreadable) {
				t.Fatalf("Git refusal = %v, want ErrRefUnreadable", cause)
			}
			if entries, err := os.ReadDir(controlRoot); err != nil || len(entries) != 0 {
				t.Fatalf("native ref control left %d entries: %v", len(entries), err)
			}
			fixture := forgetfixture.New(t, nil)
			fixture.RecordFailure(t, forgetRefusalOpID, cause)
			status := status(t, fixture, forgetRefusalOpID)
			requireFailedForgetStatus(t, status, test.reason, test.action)
			diagnostic := requireRetainedDiagnostic(t, status, forgetRefusalOpID)
			requireDiagnosticCauses(t, diagnostic, test.diagnostic, test.notPresent)
		})
	}
}

// Only an uncontested Git verdict names a specific recovery. A cancellation
// joined to the proven-acceptance verdict, or a control fault that carries
// no verdict, keeps the generic reason without a next action; an independent
// fault joined to a hidden ref keeps the hidden-ref recovery and stays in the
// diagnostic. A historical generic record is described as it was recorded.
func TestWorkspaceForgetFailureReasonsThroughStatus(t *testing.T) {
	errIndependent := errors.New("independent resource close fault")
	replaced, uninstalled := replacedCommonDirCause(t), uninstalledGitCause(t)
	tests := map[string]struct {
		cause          error
		reason, action string
		diagnostic     []string
	}{
		"verdict with cancellation": {
			cause:  errors.Join(ownedrefcontract.ErrRefUnreadable, ownedrefcontract.ErrGitAcceptsDanglingRef, context.Canceled),
			reason: workspaceresult.ForgetFailedReason,
		},
		"control fault without verdict": {
			cause:  errors.Join(ownedrefcontract.ErrRefUnreadable, errors.New("initialize native ref control repository: exit status 128")),
			reason: workspaceresult.ForgetFailedReason,
		},
		"replaced common directory": {
			cause: replaced, reason: workspaceresult.ForgetFailedReason, diagnostic: []string{workspace.ErrIdentity.Error()},
		},
		"uninstalled Git": {
			cause: uninstalled, reason: workspaceresult.ForgetFailedReason, diagnostic: []string{exec.ErrNotFound.Error()},
		},
		"replaced common directory with cancellation": {
			cause: errors.Join(replaced, context.Canceled), reason: workspaceresult.ForgetFailedReason,
		},
		"hidden ref with independent fault": {
			cause:  errors.Join(fmt.Errorf("%w: %w", ownedrefcontract.ErrRefUnreadable, ownedrefcontract.ErrHiddenOwnedRef), errIndependent),
			reason: workspaceresult.RefHiddenReason, action: "inspect_owned_ref",
			diagnostic: []string{hiddenOwnedRefCause, errIndependent.Error()},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			fixture := forgetfixture.New(t, nil)
			fixture.RecordFailure(t, forgetRefusalOpID, test.cause)
			status := status(t, fixture, forgetRefusalOpID)
			requireFailedForgetStatus(t, status, test.reason, test.action)
			diagnostic := requireRetainedDiagnostic(t, status, forgetRefusalOpID)
			for _, want := range test.diagnostic {
				if !strings.Contains(diagnostic, want) {
					t.Fatalf("diagnostic %q lost %q", diagnostic, want)
				}
			}
		})
	}
	t.Run("historical generic record", func(t *testing.T) {
		fixture := forgetfixture.New(t, nil)
		operation := fixture.Open(t, forgetRefusalOpID)
		result := workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: forgetRefusalOpID, RequestSHA256: operation.Digest(), Status: "failed", ReasonCode: workspaceresult.ForgetFailedReason}
		if err := workspacepublication.Result(t.Context(), fixture.Store, operation, result); err != nil {
			t.Fatal(err)
		}
		operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
		status := status(t, fixture, forgetRefusalOpID)
		requireFailedForgetStatus(t, status, workspaceresult.ForgetFailedReason, "")
		requireNoDiagnosticPath(t, status)
	})
}

// A diagnostic path is projected only for bytes verified present and outside
// the committed forget inventory, which may remove them.
func TestWorkspaceFailureDiagnosticPathNeedsRetainedBytes(t *testing.T) {
	cause := fmt.Errorf("%w: %w", ownedrefcontract.ErrRefUnreadable, ownedrefcontract.ErrHiddenOwnedRef)
	diagnosticBytes := []byte(cause.Error() + "\n")
	inventoried := []forgetcontract.ForgetArtifact{{OperationID: forgetRefusalOpID, Name: workspace.FailureDiagnosticName, Length: int64(len(diagnosticBytes)), SHA256: taskdigest.ComputeSHA256(diagnosticBytes)}}
	diagnosticPath := func(fixture *forgetfixture.Fixture) string {
		return filepath.Join(workspaceoperation.ScratchPath(fixture.Store.Root, forgetRefusalOpID), workspace.FailureDiagnosticName)
	}
	t.Run("missing", func(t *testing.T) {
		fixture := forgetfixture.New(t, nil)
		fixture.RecordFailure(t, forgetRefusalOpID, cause)
		if err := os.Remove(diagnosticPath(fixture)); err != nil {
			t.Fatal(err)
		}
		status := status(t, fixture, forgetRefusalOpID)
		if status.code != 1 || status.response.Workspace == nil {
			t.Fatalf("missing diagnostic status = %d %s", status.code, status.stdout)
		}
		requireNoDiagnosticPath(t, status)
	})
	t.Run("corrupt", func(t *testing.T) {
		fixture := forgetfixture.New(t, nil)
		fixture.RecordFailure(t, forgetRefusalOpID, cause)
		if err := os.WriteFile(diagnosticPath(fixture), bytes.Repeat([]byte("x"), len(diagnosticBytes)), 0o600); err != nil {
			t.Fatal(err)
		}
		status := status(t, fixture, forgetRefusalOpID)
		if status.code != 1 {
			t.Fatalf("corrupt diagnostic status = %d %s", status.code, status.stdout)
		}
		requireNoDiagnosticPath(t, status)
	})
	t.Run("inventoried and present", func(t *testing.T) {
		fixture := forgetfixture.New(t, inventoried)
		fixture.RecordFailure(t, forgetRefusalOpID, cause)
		status := status(t, fixture, forgetRefusalOpID)
		requireFailedForgetStatus(t, status, workspaceresult.RefHiddenReason, "inspect_owned_ref")
		requireNoDiagnosticPath(t, status)
	})
	t.Run("inventoried and forgotten", func(t *testing.T) {
		fixture := forgetfixture.New(t, inventoried)
		fixture.RecordFailure(t, forgetRefusalOpID, cause)
		if err := os.Remove(diagnosticPath(fixture)); err != nil {
			t.Fatal(err)
		}
		status := status(t, fixture, forgetRefusalOpID)
		requireFailedForgetStatus(t, status, workspaceresult.RefHiddenReason, "inspect_owned_ref")
		requireNoDiagnosticPath(t, status)
	})
}

// requireDiagnosticCauses holds a retained diagnostic to every expected
// cause and without the cause of the other recovery.
func requireDiagnosticCauses(t *testing.T, diagnostic string, causes []string, notPresent string) {
	t.Helper()
	for _, cause := range causes {
		if !strings.Contains(diagnostic, cause) {
			t.Fatalf("refused forget diagnostic = %q; want cause %q", diagnostic, cause)
		}
	}
	if strings.Contains(diagnostic, notPresent) {
		t.Fatalf("refused forget diagnostic = %q; want it without %q", diagnostic, notPresent)
	}
}

// replacedCommonDirCause is the refusal of a forget whose recorded common
// directory was replaced by another repository after admission.
func replacedCommonDirCause(t *testing.T) error {
	t.Helper()
	git := gitabsence.NewAffectedGit(t, gitabsence.RefusesDanglingRef)
	source := git.InitRepository(t, "replaced")
	identity, err := workspacecheckout.DirectoryIdentity(source.CommonDir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(source.CommonDir, source.CommonDir+".replaced"); err != nil {
		t.Fatal(err)
	}
	git.Run(t, source.Root, "init", "--quiet")
	err = workspacecheckout.VerifyRepositoryIdentity(source.WithCommonDirIdentity(identity))
	if !errors.Is(err, workspace.ErrIdentity) {
		t.Fatalf("replaced common directory = %v, want ErrIdentity", err)
	}
	return err
}

// uninstalledGitCause is the refusal of a forget whose Git was uninstalled
// after admission.
func uninstalledGitCause(t *testing.T) error {
	t.Helper()
	git := gitabsence.NewAffectedGit(t, gitabsence.RefusesDanglingRef)
	source := git.InitRepository(t, "uninstalled")
	git.Git.Executable = "delegate-uninstalled-git"
	err := git.Git.DeleteRefs(t.Context(), source, forgetRefusalPrefix, []forgetcontract.ForgetRef{{Ref: forgetRefusalPrefix + "capture", ExpectedOID: source.BaseOID}})
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("forget with Git uninstalled = %v, want exec.ErrNotFound", err)
	}
	return err
}

func danglingForgetCause(t *testing.T, git gitabsence.AffectedGit) error {
	source := git.InitRepository(t, "files")
	ref := forgetRefusalPrefix + "capture-dangling"
	git.Run(t, source.Root, "symbolic-ref", ref, "refs/heads/deleted")
	return git.Git.DeleteRefs(t.Context(), source, forgetRefusalPrefix, []forgetcontract.ForgetRef{{Ref: ref, ExpectedOID: source.BaseOID}})
}

func bulkReftableForgetCause(t *testing.T, git gitabsence.AffectedGit) error {
	if !git.Succeeds(t, git.Base, "init", "--quiet", "--ref-format=reftable", filepath.Join(git.Base, "reftable-support")) {
		t.Skip("native Git refused reftable initialization; bulk reftable refusal not exercised on this host")
	}
	source := git.InitRepository(t, "reftable", "--ref-format=reftable")
	refs := make([]forgetcontract.ForgetRef, 0, largeForgetRefsCount)
	for index := range largeForgetRefsCount {
		refs = append(refs, forgetcontract.ForgetRef{Ref: fmt.Sprintf("%sabsent-%02d", forgetRefusalPrefix, index), ExpectedOID: source.BaseOID})
	}
	return git.Git.DeleteRefs(t.Context(), source, forgetRefusalPrefix, refs)
}

// status runs workspace status for operationID through the CLI and its JSON
// writer.
func status(t *testing.T, f *forgetfixture.Fixture, operationID string) forgetStatus {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := responseclock.Run(t, func() int {
		return app.Run([]string{"--root", f.Store.Root, "workspace", "status", f.Resource.Request().WorkspaceID, "--operation", operationID, "--json"}, &stdout, &stderr, app.Dependencies{})
	})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("workspace status exit %d stdout %q stderr %q: %v", code, stdout.String(), stderr.String(), err)
	}
	return forgetStatus{code: code, response: response, stdout: stdout.String()}
}

// requireFailedForgetStatus holds the failed forget's public outcome: exit 1,
// its reason at the workspace and operation level, the reason's next action,
// and the operation failure stated once.
func requireFailedForgetStatus(t *testing.T, status forgetStatus, reason, action string) {
	t.Helper()
	view := status.response.Workspace
	if status.code != 1 || view == nil || view.ReasonCode != reason || view.NextAction != action ||
		view.Operation == nil || view.Operation.Status != "failed" || view.Operation.ReasonCode != reason {
		t.Fatalf("failed forget status = exit %d %s; want exit 1 reason %q next action %q", status.code, status.stdout, reason, action)
	}
	if status.response.Error != "workspace operation failed: "+reason {
		t.Fatalf("failed forget error = %q; want the operation failure stated once", status.response.Error)
	}
}

// requireRetainedDiagnostic returns the bytes read through the one retained
// error.txt descriptor's own path.
func requireRetainedDiagnostic(t *testing.T, status forgetStatus, operationID string) string {
	t.Helper()
	for _, artifact := range status.response.Workspace.Artifacts {
		if artifact.Name != workspace.FailureDiagnosticName {
			continue
		}
		if artifact.OperationID != operationID || artifact.EvidenceState != "retained" || artifact.Path == "" {
			t.Fatalf("failure diagnostic descriptor = %+v; want retained with a path", artifact)
		}
		data, err := os.ReadFile(artifact.Path)
		if err != nil || int64(len(data)) != artifact.Length || taskdigest.ComputeSHA256(data) != artifact.SHA256 {
			t.Fatalf("diagnostic read through its path: %d bytes, %v; descriptor %+v", len(data), err, artifact)
		}
		return string(data)
	}
	t.Fatalf("failed forget status has no diagnostic descriptor: %s", status.stdout)
	return ""
}

func requireNoDiagnosticPath(t *testing.T, status forgetStatus) {
	t.Helper()
	if status.response.Workspace == nil {
		return
	}
	for _, artifact := range status.response.Workspace.Artifacts {
		if artifact.Name == workspace.FailureDiagnosticName && artifact.Path != "" {
			t.Fatalf("unretained diagnostic projected a path: %s", status.stdout)
		}
	}
}
