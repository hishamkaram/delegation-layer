package stage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	filesource "github.com/hishamkaram/delegation-layer/internal/remotefiles/source"
)

func TestInterruptedTransferResumesAndMaterializesIndependentBytes(t *testing.T) {
	ctx := context.Background()
	root := fixture.Root(t)
	entry := fixture.Entry("src/main.txt", "hello world")
	manifest := filemanifest.Manifest{Entries: []filemanifest.Entry{entry}}
	stage, err := OpenStage(root, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(ctx, entry.Path, 0, []byte("hello ")); err != nil {
		t.Fatal(err)
	}
	// Re-open represents a new invocation; offset is derived from synced bytes.
	stage, err = OpenStage(root, manifest)
	if err != nil {
		t.Fatal(err)
	}
	offset, err := stage.Offset(ctx, entry.Path)
	if err != nil || offset != 6 {
		t.Fatalf("offset=%d err=%v", offset, err)
	}
	if err = stage.WriteChunk(ctx, entry.Path, offset, []byte("world")); err != nil {
		t.Fatal(err)
	}
	if err = stage.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	destination := fixture.Root(t)
	if err = stage.Materialize(ctx, destination); err != nil {
		t.Fatal(err)
	}
	actual, err := destination.ReadFile(entry.Path)
	if err != nil || string(actual) != "hello world" {
		t.Fatalf("bytes=%q err=%v", actual, err)
	}
	fixture.Write(t, destination, entry.Path, "changed")
	offset, err = stage.Offset(ctx, entry.Path)
	if err != nil || offset != 11 {
		t.Fatalf("source mutated: offset=%d err=%v", offset, err)
	}
	if err = stage.Materialize(ctx, destination); !errors.Is(err, transferfault.ErrConflict) {
		t.Fatalf("overwrite accepted: %v", err)
	}
}

func TestExecutableModeNormalizedAndCanceledTransferPreserved(t *testing.T) {
	source := fixture.Root(t)
	fixture.Write(t, source, "script", "source script")
	if err := source.Chmod("script", 0o777); err != nil {
		t.Fatal(err)
	}
	manifest, err := (filesource.ManifestSource{Root: source}).BuildManifest(context.Background(), []string{"script"})
	if err != nil {
		t.Fatal(err)
	}
	stageRoot := fixture.Root(t)
	stage, err := OpenStage(stageRoot, manifest)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = stage.WriteChunk(ctx, "script", 0, []byte("source script")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(context.Background(), "script", 0, []byte("source script")); err != nil {
		t.Fatal(err)
	}
	if err = stage.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	destination := fixture.Root(t)
	if err = stage.Materialize(context.Background(), destination); err != nil {
		t.Fatal(err)
	}
	info, err := destination.Stat("script")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("mode=%v", info.Mode())
	}
	if filepath.IsAbs(manifest.Entries[0].Path) {
		t.Fatal("manifest exposed absolute path")
	}
}
