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

func fixtureRunnerWithInventory(fixture checkoutFixture, paths ...string) *recordingGitRunner {
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	handler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		if slices.Equal(command.Args[3:], []string{"worktree", "list", "--porcelain", "-z"}) {
			return gitfixture.WriteOutput(command, string(gitfixture.Inventory(paths...)))
		}
		return handler(command)
	}
	return runner
}

func TestInspectCleanupIgnoresUnrelatedRegularFileRegistration(t *testing.T) {
	fixture := newCheckoutFixture(t)
	unrelated := filepath.Join(fixture.root, "unrelated-worktree")
	if err := os.WriteFile(unrelated, []byte("unrelated path became a regular file"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := fixtureRunnerWithInventory(fixture, unrelated, fixture.checkout.CheckoutPath)
	got, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if err != nil || got.CheckoutPath != fixture.checkout.CheckoutPath {
		t.Fatalf("unrelated filesystem type invalidated the owned target: %+v %v", got, err)
	}
}

func TestDuplicateTargetRegistrationCannotAuthorizeUnlockOrRemoval(t *testing.T) {
	fixture := newCheckoutFixture(t)
	alias := gitfixture.ParentAlias(t, fixture.checkout.CheckoutPath)
	runner := fixtureRunnerWithInventory(fixture, fixture.checkout.CheckoutPath, alias)
	if err := (Git{Runner: runner}).Remove(context.Background(), fixture.checkout); !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("ambiguous target removal error=%v", err)
	}
	for _, call := range runner.calls {
		args := call.Args[3:]
		if len(args) >= 2 && args[0] == "worktree" && (args[1] == "unlock" || args[1] == "remove") {
			t.Fatalf("ambiguous registration authorized destructive Git command: %v", args)
		}
	}
}

func TestVerifyRemovedDistinguishesTargetAliasFromUnrelatedFile(t *testing.T) {
	fixture := newCheckoutFixture(t)
	alias := gitfixture.ParentAlias(t, fixture.checkout.CheckoutPath)
	if err := os.RemoveAll(fixture.checkout.CheckoutPath); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(fixture.root, "unrelated-file")
	if err := os.WriteFile(unrelated, []byte("not a worktree directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := fixtureRunnerWithInventory(fixture, unrelated, alias)
	if err := (Git{Runner: runner}).VerifyRemoved(context.Background(), fixture.checkout); !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("stale alias registration became proof of removal: %v", err)
	}
	runner = fixtureRunnerWithInventory(fixture, unrelated)
	if err := (Git{Runner: runner}).VerifyRemoved(context.Background(), fixture.checkout); err != nil {
		t.Fatalf("unrelated regular file blocked exact absence proof: %v", err)
	}
}

func TestInspectCleanupIgnoresStaleRegistrationWithMissingParent(t *testing.T) {
	fixture := newCheckoutFixture(t)
	stalePath := filepath.Join(fixture.root, "removed-parent", "stale-worktree")
	if _, err := os.Stat(filepath.Dir(stalePath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale registration parent = %v, want absent", err)
	}

	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}) {
			output := "worktree " + fixture.root + "\x00HEAD " + gitfixture.BaseOID + "\x00"
			output += "worktree " + stalePath + "\x00HEAD " + gitfixture.HeadOID + "\x00"
			output += "worktree " + fixture.checkout.CheckoutPath + "\x00HEAD " + gitfixture.BaseOID + "\x00locked\x00"
			return gitfixture.WriteOutput(command, output)
		}
		return baseHandler(command)
	}

	got, err := (Git{Runner: runner}).InspectCleanup(context.Background(), fixture.checkout.Source, fixture.checkout.CheckoutPath)
	if err != nil {
		t.Fatalf("inspect cleanup with stale registration: %v", err)
	}
	if got.CheckoutPath != fixture.checkout.CheckoutPath {
		t.Fatalf("checkout path = %q, want %q", got.CheckoutPath, fixture.checkout.CheckoutPath)
	}
}
