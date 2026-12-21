package stage

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

func TestCorruptIncompleteAndConflictingTransferNeverCommits(t *testing.T) {
	for _, content := range []string{"wrong", "he"} {
		t.Run(content, func(t *testing.T) {
			root := fixture.Root(t)
			entry := fixture.Entry("file", "hello")
			stage, err := OpenStage(root, filemanifest.Manifest{Entries: []filemanifest.Entry{entry}})
			if err != nil {
				t.Fatal(err)
			}
			if err = stage.WriteChunk(context.Background(), "file", 0, []byte(content)); err != nil {
				t.Fatal(err)
			}
			if err = stage.Commit(context.Background()); !errors.Is(err, transferfault.ErrConflict) {
				t.Fatalf("corruption accepted: %v", err)
			}
			if err = stage.WriteChunk(context.Background(), "file", 0, []byte("hello")); !errors.Is(err, transferfault.ErrConflict) {
				t.Fatalf("offset conflict accepted: %v", err)
			}
		})
	}
}

func TestCommitSettlesInterruptedLinkPublication(t *testing.T) {
	root := fixture.Root(t)
	entry := fixture.Entry("file", "data")
	stage, err := OpenStage(root, filemanifest.Manifest{Entries: []filemanifest.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(context.Background(), "file", 0, []byte("data")); err != nil {
		t.Fatal(err)
	}
	part, complete := objectpath.Names(entry)
	if err = root.Link(part, complete); err != nil {
		t.Fatal(err)
	}
	if err = stage.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = root.Lstat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial retained: %v", err)
	}
}
