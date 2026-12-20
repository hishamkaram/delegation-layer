package taskimage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

type Snapshot map[string]string

func Capture(t *testing.T, root, id string) Snapshot {
	t.Helper()
	snapshot := Snapshot{}
	base := filepath.Join(root, "tasks", id)
	err := filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		snapshot[strings.TrimPrefix(path, base)] = taskdigest.ComputeSHA256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func Equal(a, b Snapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for path, digest := range a {
		if b[path] != digest {
			return false
		}
	}
	return true
}
