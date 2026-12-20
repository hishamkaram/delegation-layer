package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

type verifyRemovedCase struct {
	name             string
	removePath       bool
	keepRegistration bool
	wantErr          bool
	wantIdentity     bool
}

func TestVerifyRemovedRequiresPathAndRegistrationAbsence(t *testing.T) {
	tests := []verifyRemovedCase{
		{name: "both absent", removePath: true},
		{name: "path remains", keepRegistration: false, wantErr: true, wantIdentity: true},
		{name: "registration remains", removePath: true, keepRegistration: true, wantErr: true, wantIdentity: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runVerifyRemovedCase(t, test)
		})
	}
}

func runVerifyRemovedCase(t *testing.T, test verifyRemovedCase) {
	t.Helper()
	fixture := newCheckoutFixture(t)
	if test.removePath {
		if err := os.RemoveAll(fixture.checkout.CheckoutPath); err != nil {
			t.Fatal(err)
		}
	}
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}) && !test.keepRegistration {
			return gitfixture.WriteOutput(command, "worktree "+fixture.root+"\x00HEAD "+gitfixture.BaseOID+"\x00")
		}
		return baseHandler(command)
	}
	err := (Git{Runner: runner}).VerifyRemoved(context.Background(), fixture.checkout)
	if test.wantErr && err == nil {
		t.Fatal("verification unexpectedly succeeded")
	}
	if test.wantIdentity && !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want ErrIdentityMismatch", err)
	}
	if !test.wantErr && err != nil {
		t.Fatal(err)
	}
}
