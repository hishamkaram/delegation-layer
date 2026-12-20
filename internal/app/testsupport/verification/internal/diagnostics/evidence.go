package diagnostics

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// AssertClosed requires both empty diagnostics to exist
// and, where the host exposes its descriptor table, no open descriptor to them.
func AssertClosed(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation) {
	t.Helper()
	scratch := workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID)
	diagnostics := make(map[string]bool)
	for _, name := range []string{"stdout", "stderr"} {
		path, err := filepath.EvalSymlinks(filepath.Join(scratch, name))
		if err != nil {
			t.Fatalf("verification lost its %s diagnostic: %v", name, err)
		}
		if info, statErr := os.Lstat(path); statErr != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			t.Fatalf("%s diagnostic = %v, %v; want an empty regular file", name, info, statErr)
		}
		diagnostics[path] = true
	}
	descriptors, err := os.ReadDir("/proc/self/fd")
	if errors.Is(err, os.ErrNotExist) {
		return // This host does not expose descriptor targets; closure stays covered on Linux.
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range descriptors {
		target, readErr := os.Readlink(filepath.Join("/proc/self/fd", descriptor.Name()))
		if errors.Is(readErr, os.ErrNotExist) {
			continue // The descriptor closed after the directory was listed.
		}
		if readErr != nil {
			t.Fatal(readErr)
		}
		if diagnostics[target] {
			t.Fatalf("verification left diagnostic %s open", target)
		}
	}
}

func Stdout(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
