package taskfixture

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

type ObservationTreeEntry struct {
	path   string
	mode   fs.FileMode
	sha256 string
}

func ObservationTree(t *testing.T, root string) []ObservationTreeEntry {
	t.Helper()
	var result []ObservationTreeEntry
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		row := ObservationTreeEntry{path: path, mode: info.Mode()}
		if info.Mode().IsRegular() {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			row.sha256 = taskdigest.ComputeSHA256(data)
		}
		result = append(result, row)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
