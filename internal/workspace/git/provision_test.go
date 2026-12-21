package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestProvisionVerifiesLinkedCheckoutRegistrationAndBacklink(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	checkoutPath := filepath.Join(gitfixture.Directory(t), "checkout")
	adminDir := filepath.Join(gitDir, "worktrees", "managed")
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	runner := newRepositoryFixtureRunner(root, checkoutPath, adminDir, gitfixture.BaseOID)
	git := Git{Runner: runner}
	checkout, err := git.Provision(context.Background(), source, checkoutPath)
	if err != nil {
		t.Fatal(err)
	}
	if checkout.CheckoutPath != checkoutPath || checkout.Workdir != checkoutPath || checkout.AdminDir != adminDir || checkout.AdminBacklink != adminDir {
		t.Fatalf("checkout identity = %+v", checkout)
	}
	if !gitfixture.ContainsArgs(runner.calls, []string{"worktree", "add", "--detach", "--lock", checkoutPath, gitfixture.BaseOID}) {
		t.Fatal("provision did not use detached locked worktree creation")
	}
}

func TestInspectProvisionedReconcilesExistingDetachedLockedCheckout(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	git := Git{Runner: runner}
	got, err := git.InspectProvisioned(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != fixture.checkout {
		t.Fatalf("checkout = %+v, want %+v", got, fixture.checkout)
	}
	if gitfixture.ContainsArgs(runner.calls, []string{"worktree", "add", "--detach", "--lock", fixture.checkout.CheckoutPath, gitfixture.BaseOID}) {
		t.Fatal("inspection created a worktree")
	}
}

func TestInspectProvisionedRejectsMismatchedBaseAndRegistration(t *testing.T) {
	fixture := newCheckoutFixture(t)
	source := fixture.checkout.Source
	source.BaseOID = gitfixture.HeadOID
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	_, err := (Git{Runner: runner}).InspectProvisioned(context.Background(), source, fixture.checkout.CheckoutPath)
	if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want ErrIdentityMismatch", err)
	}
}

func TestInspectCleanupAndCaptureAllowMissingMappedWorkdir(t *testing.T) {
	fixture := newCheckoutFixture(t)
	nested := filepath.Join(fixture.checkout.CheckoutPath, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture.checkout.Source.RelativeCwd = "nested"
	fixture.checkout.Workdir = nested
	if err := os.Remove(nested); err != nil {
		t.Fatal(err)
	}
	runner := captureRunner(fixture, "")
	git := Git{Runner: runner}
	got, err := git.InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Workdir != nested {
		t.Fatalf("cleanup workdir = %q, want declared missing path %q", got.Workdir, nested)
	}
	if _, err := git.BuildCapture(context.Background(), fixture.checkout, fixture.scratch); err != nil {
		t.Fatalf("capture with missing mapped workdir: %v", err)
	}
	if _, err := git.InspectProvisioned(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath); err == nil {
		t.Fatal("provision inspection accepted a missing mapped workdir")
	}
}

func TestInspectCleanupRejectsEitherAdminBacklinkDirection(t *testing.T) {
	tests := []struct {
		name string
		edit func(t *testing.T, fixture checkoutFixture)
	}{
		{
			name: "checkout gitdir backlink",
			edit: func(t *testing.T, fixture checkoutFixture) {
				otherAdmin := filepath.Join(fixture.root, ".git", "worktrees", "other")
				if err := os.MkdirAll(otherAdmin, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(fixture.checkout.CheckoutPath, ".git"), []byte("gitdir: "+otherAdmin+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "admin gitdir backlink",
			edit: func(t *testing.T, fixture checkoutFixture) {
				otherCheckout := filepath.Join(gitfixture.Directory(t), "other")
				if err := os.Mkdir(otherCheckout, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(otherCheckout, ".git"), []byte("foreign\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(fixture.checkout.AdminDir, "gitdir"), []byte(filepath.Join(otherCheckout, ".git")+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCheckoutFixture(t)
			test.edit(t, fixture)
			runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
			_, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
			if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
				t.Fatalf("error = %v, want ErrIdentityMismatch", err)
			}
			if gitfixture.ContainsArgs(runner.calls, []string{"worktree", "unlock", fixture.checkout.CheckoutPath}) || gitfixture.ContainsArgs(runner.calls, []string{"worktree", "remove", "--force", fixture.checkout.CheckoutPath}) {
				t.Fatal("read-only cleanup inspection attempted native cleanup")
			}
		})
	}
}

func TestInspectCleanupRejectsMalformedAdminBacklink(t *testing.T) {
	fixture := newCheckoutFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.checkout.AdminDir, "gitdir"), []byte("not-a-path\nextra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	_, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want typed identity mismatch", err)
	}
}

func TestInspectCleanupRequiresExactNativeRegistration(t *testing.T) {
	fixture := newCheckoutFixture(t)
	unrelated := filepath.Join(gitfixture.Directory(t), "unrelated")
	if err := os.Mkdir(unrelated, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}) {
			return gitfixture.WriteOutput(command, "worktree "+fixture.root+"\x00HEAD "+gitfixture.BaseOID+"\x00worktree "+unrelated+"\x00HEAD "+gitfixture.HeadOID+"\x00")
		}
		return baseHandler(command)
	}
	_, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want ErrIdentityMismatch", err)
	}
	if gitfixture.ContainsArgs(runner.calls, []string{"worktree", "remove", "--force", fixture.checkout.CheckoutPath}) {
		t.Fatal("inspection attempted to remove an unrelated registration")
	}
}

func TestInspectCleanupClassifiesMalformedNativeRegistrationAsIdentity(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}) {
			return gitfixture.WriteOutput(command, "worktree "+fixture.checkout.CheckoutPath)
		}
		return baseHandler(command)
	}
	_, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want typed ErrIdentityMismatch", err)
	}
}

func TestRemoveRetriesAfterUnlockWithoutUnlockingAgain(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	state := &removeRecoveryState{fixture: fixture, baseHandler: runner.handler, locked: true, failRemove: true}
	runner.handler = state.handle
	git := Git{Runner: runner}
	if err := git.Remove(context.Background(), fixture.checkout); err == nil {
		t.Fatal("first removal unexpectedly succeeded")
	}
	if err := git.Remove(context.Background(), fixture.checkout); err != nil {
		t.Fatalf("retry removal: %v", err)
	}
	if state.unlockCalls != 1 || state.removeCalls != 2 {
		t.Fatalf("unlock calls = %d, remove calls = %d, want 1 and 2", state.unlockCalls, state.removeCalls)
	}
}

type removeRecoveryState struct {
	fixture     checkoutFixture
	baseHandler func(*exec.Cmd) error
	locked      bool
	removed     bool
	failRemove  bool
	unlockCalls int
	removeCalls int
}

func (s *removeRecoveryState) handle(command *exec.Cmd) error {
	args := command.Args[3:]
	switch {
	case slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}):
		output := "worktree " + s.fixture.root + "\x00HEAD " + gitfixture.BaseOID + "\x00"
		if !s.removed {
			output += "worktree " + s.fixture.checkout.CheckoutPath + "\x00HEAD " + gitfixture.BaseOID + "\x00"
			if s.locked {
				output += "locked\x00"
			}
		}
		return gitfixture.WriteOutput(command, output)
	case slices.Equal(args, []string{"worktree", "unlock", s.fixture.checkout.CheckoutPath}):
		s.unlockCalls++
		if !s.locked {
			return gitfixture.ExitError(1)
		}
		s.locked = false
		return nil
	case slices.Equal(args, []string{"worktree", "remove", "--force", s.fixture.checkout.CheckoutPath}):
		s.removeCalls++
		if s.failRemove {
			s.failRemove = false
			return errors.New("simulated crash after unlock")
		}
		s.removed = true
		if err := os.RemoveAll(s.fixture.checkout.CheckoutPath); err != nil {
			return err
		}
		return nil
	default:
		return s.baseHandler(command)
	}
}

func TestProvisionRejectsCheckoutNestedInSourceRepository(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(root, "managed")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	checkoutPath := filepath.Join(parent, "checkout")
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	runner := newRepositoryFixtureRunner(root, checkoutPath, filepath.Join(gitDir, "worktrees", "managed"), gitfixture.BaseOID)
	_, err := (Git{Runner: runner}).Provision(context.Background(), source, checkoutPath)
	if !errors.Is(err, gitrepo.ErrInvalidGitContext) {
		t.Fatalf("error = %v, want ErrInvalidGitContext", err)
	}
	if gitfixture.ContainsArgs(runner.calls, []string{"worktree", "add", "--detach", "--lock", checkoutPath, gitfixture.BaseOID}) {
		t.Fatal("nested source checkout reached Git worktree creation")
	}
}
