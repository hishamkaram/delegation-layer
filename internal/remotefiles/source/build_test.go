package source

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
)

func TestManifestRejectsLinksAndSymlinkParents(t *testing.T) {
	root := fixture.Root(t)
	fixture.Write(t, root, "file", "data")
	if err := root.Link("file", "hard"); err != nil {
		t.Fatal(err)
	}
	if _, err := (ManifestSource{Root: root}).BuildManifest(context.Background(), []string{"hard"}); err == nil {
		t.Fatal("hardlink accepted")
	}
	if err := root.Mkdir("dir", 0o700); err != nil {
		t.Fatal(err)
	}
	fixture.Write(t, root, "dir/nested", "data")
	if err := root.Symlink("dir", "alias"); err != nil {
		t.Fatal(err)
	}
	if _, err := (ManifestSource{Root: root}).BuildManifest(context.Background(), []string{"alias/nested"}); err == nil {
		t.Fatal("symlink parent accepted")
	}
	if err := root.Symlink("dir/nested", "link"); err != nil {
		t.Fatal(err)
	}
	if _, err := (ManifestSource{Root: root}).BuildManifest(context.Background(), []string{"link"}); err == nil {
		t.Fatal("symlink accepted")
	}
}
