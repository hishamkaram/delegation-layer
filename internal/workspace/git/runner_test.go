package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

type recordingGitRunner struct {
	calls   []*exec.Cmd
	handler func(*exec.Cmd) error
}

func (r *recordingGitRunner) Run(_ context.Context, command *exec.Cmd) error {
	r.calls = append(r.calls, command)
	if r.handler == nil {
		return nil
	}
	return r.handler(command)
}

func newRepositoryFixtureRunner(root, checkout, admin, head string) *recordingGitRunner {
	return &recordingGitRunner{handler: gitfixture.Repository(root, checkout, admin, head)}
}

type checkoutFixture struct {
	root     string
	checkout gitrepo.Checkout
	scratch  string
	command  func(*exec.Cmd) error
}

func newCheckoutFixture(t *testing.T) checkoutFixture {
	t.Helper()
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	checkoutPath := filepath.Join(gitfixture.Directory(t), "checkout")
	adminDir := filepath.Join(gitDir, "worktrees", "managed")
	if err := gitfixture.CreateCheckout(checkoutPath, adminDir); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	checkout := gitrepo.Checkout{Source: source, CheckoutPath: checkoutPath, Workdir: checkoutPath, AdminDir: adminDir, AdminBacklink: adminDir}
	fixture := checkoutFixture{root: root, checkout: checkout, scratch: filepath.Join(gitfixture.Directory(t), "scratch")}
	if err := os.Mkdir(fixture.scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := newRepositoryFixtureRunner(root, checkoutPath, adminDir, gitfixture.BaseOID)
	fixture.command = runner.handler
	return fixture
}
