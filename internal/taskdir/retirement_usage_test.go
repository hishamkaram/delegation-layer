package taskdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskLogicalBytesCountsOnlyRegularFilesWithoutFollowingLinks(t *testing.T) {
	s := testStore(t)
	id := strings.Repeat("e", 32)
	dir := filepath.Join(s.Root, "tasks", id)
	must(t, os.MkdirAll(filepath.Join(dir, "nested"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "a"), make([]byte, 100), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "nested", "b"), make([]byte, 23), 0o600))
	outside := filepath.Join(t.TempDir(), "outside")
	must(t, os.WriteFile(outside, make([]byte, 4096), 0o600))
	must(t, os.Symlink(outside, filepath.Join(dir, "link")))
	got, err := s.TaskLogicalBytesContext(t.Context(), id)
	if err != nil || got != 123 {
		t.Fatalf("logical bytes = %d, %v; want 123", got, err)
	}
	if _, err = s.TaskLogicalBytesContext(t.Context(), "../escape"); err == nil {
		t.Fatal("an invalid task ID was measured")
	}
}

func TestRetentionObservationPortsCreateNothing(t *testing.T) {
	s := testStore(t)
	pending, err := s.PendingRetirementReclamationContext(t.Context())
	if err != nil || pending != 0 {
		t.Fatalf("pending = %d, %v", pending, err)
	}
	present, err := s.WorkspaceRegistryEntryExistsContext(t.Context(), "task-"+strings.Repeat("f", 32)+".json")
	if err != nil || present {
		t.Fatalf("absent registry entry = %t, %v", present, err)
	}
	for _, name := range []string{retentionDirectoryName, "workspace-registry"} {
		if _, statErr := os.Lstat(filepath.Join(s.Root, name)); !os.IsNotExist(statErr) {
			t.Fatalf("observation created %s: %v", name, statErr)
		}
	}
	must(t, os.MkdirAll(s.retentionPath(retentionTrashName, strings.Repeat("a", 32)), 0o700))
	if pending, err = s.PendingRetirementReclamationContext(t.Context()); err != nil || pending != 1 {
		t.Fatalf("pending = %d, %v; want 1", pending, err)
	}
	if _, err = s.WorkspaceRegistryEntryExistsContext(t.Context(), "../escape.json"); err == nil {
		t.Fatal("an invalid registry name was observed")
	}
}
