package workspaceread_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/workspaceread"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func TestGatewayWorkspaceInspectionUsesSavedRootIdentity(t *testing.T) {
	ctx := testcontext.Bounded(t)
	root, observation, err := rootcontext.Inspect(ctx, filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	canonical, token, err := workspaceread.Inspect(ctx, root, observation.RootToken, directory, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	identity, err := projectdir.ObservePath(ctx, canonical)
	if err != nil {
		t.Fatal(err)
	}
	want, err := projecttoken.Encode(identity)
	if err != nil || token != want {
		t.Fatalf("workspace path was not bound through Native: %v", err)
	}
	if err = os.Remove(canonical); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(canonical, 0o700); err != nil {
		t.Fatal(err)
	}
	_, replacementToken, err := workspaceread.Inspect(ctx, root, observation.RootToken, canonical, predicate.Default())
	if err != nil || replacementToken != token {
		t.Fatalf("same-path replacement changed approval: %v", err)
	}
	if _, _, err = workspaceread.Inspect(ctx, root, "different-root", directory, predicate.Default()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed root accepted: %v", err)
	}
	if _, _, err = workspaceread.Inspect(ctx, root, observation.RootToken, filepath.Join(directory, "absent"), predicate.Default()); err == nil {
		t.Fatal("workspace directory was created or inferred")
	}
}
