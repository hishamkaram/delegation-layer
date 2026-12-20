package stage

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

func stagedBytes(t *testing.T, content string) (*Stage, manifest.Entry) {
	t.Helper()
	root := fixture.Root(t)
	entry := fixture.Entry("src/nested/data", "hello")
	stage, err := OpenStage(root, manifest.Manifest{Entries: []manifest.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.WriteChunk(t.Context(), entry.Path, 0, []byte(content)); err != nil {
		t.Fatal(err)
	}
	return stage, entry
}

func requirePublishedAlias(t *testing.T, root *os.Root, name string) os.FileInfo {
	t.Helper()
	final, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range files {
		info, statErr := root.Lstat(alias.Name())
		if statErr != nil {
			t.Fatal(statErr)
		}
		if os.SameFile(final, info) {
			return final
		}
	}
	t.Fatal("partial name was lost before the published file was proven")
	return nil
}

func TestMaterializeProvesNestedParentsBeforeRetiringPartial(t *testing.T) {
	stage, entry := stagedBytes(t, "hello")
	if err := stage.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	destination := fixture.Root(t)
	fault := errors.New("directory barrier refused")
	var paths []string
	failAt := "src/nested"
	stage.publisher.SyncDirectory = func(root *os.Root, name string) error {
		paths = append(paths, name)
		if name == failAt {
			return fault
		}
		return barrier.Directory(root, name)
	}
	var winner os.FileInfo
	for index, name := range []string{"src/nested", "src", "."} {
		failAt, paths = name, nil
		err := stage.Materialize(t.Context(), destination)
		if !errors.Is(err, fault) || !slices.Equal(paths, []string{"src/nested", "src", "."}[:index+1]) {
			t.Fatalf("materialization with %q barrier refused got %v, err=%v", failAt, paths, err)
		}
		current := requirePublishedAlias(t, destination, entry.Path)
		if winner != nil && !os.SameFile(winner, current) {
			t.Fatal("retry replaced the linked file")
		}
		winner = current
	}
	failAt, paths = "", nil
	if err := stage.Materialize(t.Context(), destination); err != nil {
		t.Fatal(err)
	}
	requireRecoveredWinner(t, destination, entry.Path, winner)
	// A visible final alone may also be the result of a failed cleanup sync.
	failAt, paths = "src", nil
	if err := stage.Materialize(t.Context(), destination); !errors.Is(err, fault) {
		t.Fatalf("visible final with unproven parent: barriers=%v, err=%v", paths, err)
	}
	failAt = ""
	if err := stage.Materialize(t.Context(), destination); err != nil {
		t.Fatal(err)
	}
	requireRecoveredWinner(t, destination, entry.Path, winner)
}

func requireRecoveredWinner(t *testing.T, destination *os.Root, name string, winner os.FileInfo) {
	t.Helper()
	final, err := destination.Lstat(name)
	if err != nil || !os.SameFile(winner, final) {
		t.Fatalf("winner after recovery: %+v, %v", final, err)
	}
	files, err := os.ReadDir(destination.Name())
	if err != nil || len(files) != 1 || files[0].Name() != "src" {
		t.Fatalf("partial cleanup: %v, %v", files, err)
	}
	data, err := destination.ReadFile(name)
	if err != nil || string(data) != "hello" {
		t.Fatalf("recovered destination = %q, %v", data, err)
	}
}

func TestCommitPreservesUnexpectedLinks(t *testing.T) {
	for _, state := range []string{"separate files", "third link"} {
		t.Run(state, func(t *testing.T) {
			stage, entry := stagedBytes(t, "hello")
			part, final := objectpath.Names(entry)
			if state == "separate files" {
				fixture.Write(t, stage.root, final, "hello")
			} else {
				if err := stage.root.Link(part, final); err != nil {
					t.Fatal(err)
				}
				if err := stage.root.Link(part, "unexpected"); err != nil {
					t.Fatal(err)
				}
			}
			err := stage.Commit(t.Context())
			if err == nil || (state == "separate files" && !errors.Is(err, transferfault.ErrConflict)) {
				t.Fatalf("unexpected commit result: %v", err)
			}
			requireConflictPreserved(t, stage.root, part, final, "hello")
		})
	}
}

func TestCommitProvesWinnerBeforeCleanupAndOnReplay(t *testing.T) {
	stage, entry := stagedBytes(t, "hello")
	part, final := objectpath.Names(entry)
	fault := errors.New("uncertain root")
	stage.publisher.SyncDirectory = func(*os.Root, string) error { return fault }
	if err := stage.Commit(t.Context()); !errors.Is(err, fault) {
		t.Fatalf("commit = %v", err)
	}
	winner, err := stage.root.Lstat(final)
	if err != nil {
		t.Fatal(err)
	}
	if offset, offsetErr := stage.Offset(t.Context(), entry.Path); offset != 0 || !errors.Is(offsetErr, fault) {
		t.Fatalf("offset during uncertain commit = %d, %v", offset, offsetErr)
	}
	alias, err := stage.root.Lstat(part)
	if err != nil || !os.SameFile(alias, winner) {
		t.Fatalf("partial lost before proof: %+v, %v", alias, err)
	}
	stage.publisher.SyncDirectory = barrier.Directory
	if err = stage.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = stage.root.Lstat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial after recovery: %v", err)
	}
	stage.publisher.SyncDirectory = func(*os.Root, string) error { return fault }
	if err = stage.Commit(t.Context()); !errors.Is(err, fault) {
		t.Fatalf("replay without proof = %v", err)
	}
	stage.publisher.SyncDirectory = barrier.Directory
	if err = stage.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	published, err := stage.root.Lstat(final)
	if err != nil || !os.SameFile(winner, published) {
		t.Fatalf("commit replaced winner: %+v, %v", published, err)
	}
}

func TestCommitPreservesConflictingInterruptedPublication(t *testing.T) {
	stage, entry := stagedBytes(t, "wrong")
	part, final := objectpath.Names(entry)
	if err := stage.root.Link(part, final); err != nil {
		t.Fatal(err)
	}
	if err := stage.Commit(t.Context()); !errors.Is(err, transferfault.ErrConflict) {
		t.Fatalf("wrong bytes accepted: %v", err)
	}
	requireConflictPreserved(t, stage.root, part, final, "wrong")
}

func requireConflictPreserved(t *testing.T, root *os.Root, part, final, want string) {
	t.Helper()
	for _, name := range []string{part, final} {
		data, err := root.ReadFile(name)
		if err != nil || string(data) != want {
			t.Fatalf("conflict altered %q: %q, %v", name, data, err)
		}
	}
}

func TestOffsetRefusesUnprovenPartialName(t *testing.T) {
	root := fixture.Root(t)
	entry := fixture.Entry("file", "hello")
	stage, err := OpenStage(root, manifest.Manifest{Entries: []manifest.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("partial name barrier refused")
	stage.publisher.SyncDirectory = func(*os.Root, string) error { return fault }
	if err = stage.WriteChunk(t.Context(), entry.Path, 0, []byte("he")); !errors.Is(err, fault) {
		t.Fatalf("partial write = %v", err)
	}
	if offset, offsetErr := stage.Offset(t.Context(), entry.Path); !errors.Is(offsetErr, fault) || offset != 0 {
		t.Fatalf("offset of unproven partial = %d, %v", offset, offsetErr)
	}
	stage.publisher.SyncDirectory = barrier.Directory
	if offset, offsetErr := stage.Offset(t.Context(), entry.Path); offsetErr != nil || offset != 2 {
		t.Fatalf("recovered offset = %d, %v", offset, offsetErr)
	}
}

func TestDirectCommitReprovesPartialAfterFailedFileSync(t *testing.T) {
	root := fixture.Root(t)
	entry := fixture.Entry("file", "hello")
	files := manifest.Manifest{Entries: []manifest.Entry{entry}}
	stage, err := OpenStage(root, files)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("file barrier refused")
	stage.syncFile = func(*os.File) error { return fault }
	if err = stage.WriteChunk(t.Context(), entry.Path, 0, []byte("hello")); !errors.Is(err, fault) {
		t.Fatalf("write = %v", err)
	}
	retry, err := OpenStage(root, files)
	if err != nil {
		t.Fatal(err)
	}
	retry.syncFile = stage.syncFile
	if err = retry.Commit(t.Context()); !errors.Is(err, fault) {
		t.Fatalf("direct commit with file proof refused = %v", err)
	}
	part, final := objectpath.Names(entry)
	if _, err = root.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published without file proof: %v", err)
	}
	partial, err := root.Lstat(part)
	if err != nil {
		t.Fatal(err)
	}
	retry.syncFile = barrier.File
	if err = retry.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	complete, err := root.Lstat(final)
	if err != nil || !os.SameFile(complete, partial) {
		t.Fatalf("commit replaced the retained partial = %+v, %v", complete, err)
	}
}
