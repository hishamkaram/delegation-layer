package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
)

func TestProjectInventoryStopsAtNativeGitBoundary(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := filepath.Join(root, "repository")
	workspace := filepath.Join(repository, "nested")
	if err = os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(repository, ".git")
	if err = os.Mkdir(git, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := PolicyFiles(workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(workspace, ".codex/config.toml"), filepath.Join(repository, ".codex/config.toml")} {
		if !slices.Contains(paths, path) {
			t.Fatalf("missing project layer %s", path)
		}
	}
	if slices.Contains(paths, filepath.Join(root, ".codex/config.toml")) {
		t.Fatal("ignored ancestor user config entered project inventory")
	}
	if err = os.WriteFile(filepath.Join(workspace, ".git"), []byte("gitdir: ../external\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nearest, err := projectRoot(workspace)
	if err != nil || nearest != workspace {
		t.Fatalf("worktree marker mismatch: %s %v", nearest, err)
	}
}

func TestProjectMarkerRejectsAliasAndSkipsIncompleteGitDirectory(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, ".git")
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	valid, err := gitRootMarker(marker)
	if err != nil || valid {
		t.Fatalf("directory without HEAD counted: %v %v", valid, err)
	}
	link := filepath.Join(root, "alias")
	if err = os.Symlink(marker, link); err != nil {
		t.Fatal(err)
	}
	if _, err = gitRootMarker(link); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
		t.Fatalf("alias accepted: %v", err)
	}
}
