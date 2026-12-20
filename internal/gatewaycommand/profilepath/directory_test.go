package profilepath_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/profilepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func TestGatewayProfileCannotOccupyNativeTaskNamespace(t *testing.T) {
	root, err := config.CanonicalizePath(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	for _, requested := range []string{root, filepath.Dir(root), filepath.Join(root, "tasks", "profile"), filepath.Join(root, "workspaces")} {
		if _, err = profilepath.Directory(root, requested); !errors.Is(err, config.ErrRootWorkspaceOverlap) {
			t.Fatalf("profile captured Native namespace %q: %v", requested, err)
		}
	}
	if got, err := profilepath.Directory(root, ""); err != nil || got != filepath.Join(root, "gateway") {
		t.Fatalf("wrong default profile: %q %v", got, err)
	}
}
