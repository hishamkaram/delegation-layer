package recordsnapshot

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func RequireUnchanged(t *testing.T, stage, root string, want map[string]string) {
	t.Helper()
	if changed := changedRecords(t, root, want); len(changed) != 0 {
		t.Errorf("%s changed durable records: %s", stage, strings.Join(changed, ", "))
	}
}

// changedRecords names each root-relative file whose digest differs from want.
func changedRecords(t *testing.T, root string, want map[string]string) []string {
	t.Helper()
	got := Read(t, root)
	paths := maps.Clone(got)
	maps.Copy(paths, want)
	var changed []string
	for path := range paths {
		if got[path] != want[path] {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			changed = append(changed, fmt.Sprintf("%s(before=%t after=%t)", relative, want[path] != "", got[path] != ""))
		}
	}
	slices.Sort(changed)
	return changed
}

func Read(t *testing.T, root string) map[string]string {
	t.Helper()
	digests := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || !entry.Type().IsRegular() {
			return walkErr
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		digests[path] = taskdigest.ComputeSHA256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return digests
}
