package checkout_test

import (
	"errors"
	"os"
	"testing"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspacecheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	checkoutfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/mapping"
)

func TestWorkspaceExecutionRejectsEscapedMappedDirectory(t *testing.T) {
	resource, cwd := checkoutfixture.New(t)
	if _, err := workspacecheckout.RegisteredExecutionCheckout(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	outside := supervisorfixturepaths.CanonicalTempDir(t)
	if err := os.Remove(cwd); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := workspacecheckout.RegisteredExecutionCheckout(t.Context(), resource); !errors.Is(err, workspace.ErrIdentity) {
		t.Fatalf("execution followed an external symlink in the retained checkout: %v", err)
	}
	if _, err := workspacecheckout.RegisteredCheckout(t.Context(), resource); err != nil {
		t.Fatalf("checkout-root evidence was lost with its mapped cwd: %v", err)
	}
}

func TestWorkspaceExecutionRequiresCwdWhileCaptureRetainsDeletedMapping(t *testing.T) {
	resource, cwd := checkoutfixture.New(t)
	if err := os.Remove(cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := workspacecheckout.RegisteredExecutionCheckout(t.Context(), resource); !errors.Is(err, workspace.ErrIdentity) {
		t.Fatalf("execution accepted a removed mapped cwd: %v", err)
	}
	if _, err := workspacecheckout.RegisteredCheckout(t.Context(), resource); err != nil {
		t.Fatalf("a removed mapped cwd blocked capture/removal of its owned root: %v", err)
	}
}
