package stage

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

func TestWriteChunkRefusesNewAliasAtWritableReopen(t *testing.T) {
	root := fixture.Root(t)
	entry := fixture.Entry("file", "hello")
	manifest := filemanifest.Manifest{Entries: []filemanifest.Entry{entry}}
	stage, err := OpenStage(root, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(t.Context(), "file", 0, []byte("he")); err != nil {
		t.Fatal(err)
	}
	// Only the test introduces a second link in this otherwise private stage,
	// after prefix verification but immediately before writable open.
	reopen := stage.reopen
	stage.reopen = func(r *os.Root, name string) (*os.File, error) {
		if linkErr := r.Link(name, "alias"); linkErr != nil {
			t.Fatal(linkErr)
		}
		return reopen(r, name)
	}
	writeErr := stage.WriteChunk(t.Context(), "file", 2, []byte("llo"))
	aliased, err := root.ReadFile("alias")
	if writeErr == nil || err != nil || string(aliased) != "he" {
		t.Fatalf("writable reopen err=%v alias=%q read=%v", writeErr, aliased, err)
	}
	if err = root.Remove("alias"); err != nil {
		t.Fatal(err)
	}
	retry, err := OpenStage(root, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = retry.WriteChunk(t.Context(), "file", 2, []byte("llo")); err != nil {
		t.Fatal(err)
	}
	if err = retry.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, complete := objectpath.Names(entry)
	final, err := root.ReadFile(complete)
	if err != nil || string(final) != "hello" {
		t.Fatalf("retry bytes = %q, err=%v", final, err)
	}
}

func TestWriteChunkKeepsVerifiedPrefixIdentityAtReopen(t *testing.T) {
	stage, entry := stagedBytes(t, "he")
	partial, _ := objectpath.Names(entry)
	reopen := stage.reopen
	stage.reopen = func(root *os.Root, name string) (*os.File, error) {
		if err := root.Rename(name, "original"); err != nil {
			t.Fatal(err)
		}
		fixture.Write(t, root, name, "xx")
		return reopen(root, name)
	}
	writeErr := stage.WriteChunk(t.Context(), entry.Path, 2, []byte("llo"))
	other, err := stage.root.ReadFile(partial)
	if writeErr == nil || err != nil || string(other) != "xx" {
		t.Fatalf("replacement prefix after rejected write: %q, write=%v, read=%v", other, writeErr, err)
	}
	if err = stage.root.Rename("original", partial); err != nil {
		t.Fatal(err)
	}
	stage.reopen = reopen
	if err = stage.WriteChunk(t.Context(), entry.Path, 2, []byte("llo")); err != nil {
		t.Fatal(err)
	}
	if err = stage.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLostChunkAcknowledgmentReplaysOnlyIdenticalBytes(t *testing.T) {
	root := fixture.Root(t)
	entry := fixture.Entry("file", "hello")
	stage, err := OpenStage(root, filemanifest.Manifest{Entries: []filemanifest.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(t.Context(), "file", 0, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(t.Context(), "file", 0, []byte("hello")); err != nil {
		t.Fatalf("identical replay refused: %v", err)
	}
	if err = stage.WriteChunk(t.Context(), "file", 0, []byte("other")); !errors.Is(err, transferfault.ErrConflict) {
		t.Fatalf("changed replay accepted: %v", err)
	}
	if err = stage.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(t.Context(), "file", 0, []byte("hello")); err != nil {
		t.Fatalf("committed replay refused: %v", err)
	}
}
