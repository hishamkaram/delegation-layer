package rootstatus

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type maintenanceStatusFile struct {
	mode     fs.FileMode
	modified time.Time
	contents string
}

type State struct {
	files   map[string]maintenanceStatusFile
	sockets map[string]fs.FileInfo
}

func Snapshot(t *testing.T, root string) State {
	t.Helper()
	snapshot := State{files: make(map[string]maintenanceStatusFile), sockets: make(map[string]fs.FileInfo)}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		file := maintenanceStatusFile{mode: info.Mode(), modified: info.ModTime()}
		if path == filepath.Join(root, ".probe") {
			file.modified = time.Time{}
		}
		switch {
		case info.Mode()&os.ModeSocket != 0:
			snapshot.sockets[path] = info
		case info.Mode().IsRegular():
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			file.contents = string(data)
		case info.IsDir():
		default:
			return os.ErrInvalid
		}
		snapshot.files[path] = file
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func RequireUnchanged(t *testing.T, root string, before State) {
	t.Helper()
	after := Snapshot(t, root)
	if !maps.Equal(before.files, after.files) || len(before.sockets) != len(after.sockets) {
		t.Fatal("status changed durable data or runtime endpoint metadata")
	}
	for path, prior := range before.sockets {
		current, found := after.sockets[path]
		if !found || !os.SameFile(prior, current) {
			t.Fatalf("status replaced runtime socket %s", path)
		}
	}
}

func RequireUpgradeUnchanged(t *testing.T, root string, before State) {
	t.Helper()
	after := Snapshot(t, root)
	// The fixture CLI logs its read-only status commands; canonical data and
	// every other root entry, including probe and recovery publications, must match.
	delete(before.files, filepath.Join(root, ".supervisor", "status"))
	delete(after.files, filepath.Join(root, ".supervisor", "status"))
	if !maps.Equal(before.files, after.files) || len(before.sockets) != len(after.sockets) {
		t.Fatal("prefix observer changed canonical records or created root entries")
	}
	for path, prior := range before.sockets {
		if current, found := after.sockets[path]; !found || !os.SameFile(prior, current) {
			t.Fatal("prefix observer changed endpoint")
		}
	}
}
