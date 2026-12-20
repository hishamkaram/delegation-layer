package projectfixture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	guardianlaunchproject "github.com/hishamkaram/delegation-layer/internal/guardian/launchproject"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"golang.org/x/sys/unix"
)

func Directory(t *testing.T) *guardianlaunchproject.ProjectDirectory {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "project")
	if err = os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close(t, file) })
	var identity unix.Stat_t
	if err = unix.Fstat(int(file.Fd()), &identity); err != nil {
		t.Fatal(err)
	}
	observed := taskdirectory.DirectoryIdentity{Path: path, Device: uint64(identity.Dev), Inode: uint64(identity.Ino)}
	return &guardianlaunchproject.ProjectDirectory{File: file, Context: taskconnector.ProjectLaunchContext{Binding: taskconnector.ConnectorContext{Project: observed}, Observed: observed}}
}

func Close(t *testing.T, file *os.File) {
	t.Helper()
	if err := file.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Errorf("close test file: %v", err)
	}
}
