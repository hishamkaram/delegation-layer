package accounting_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestTaskLogicalBytesCountsOnlyRegularFilesWithoutFollowingLinks(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	id := strings.Repeat("e", 32)
	dir := filepath.Join(s.Root, "tasks", id)
	testassert.Must(t, os.MkdirAll(filepath.Join(dir, "nested"), 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(dir, "a"), make([]byte, 100), 0o600))
	testassert.Must(t, os.WriteFile(filepath.Join(dir, "nested", "b"), make([]byte, 23), 0o600))
	outside := filepath.Join(t.TempDir(), "outside")
	testassert.Must(t, os.WriteFile(outside, make([]byte, 4096), 0o600))
	testassert.Must(t, os.Symlink(outside, filepath.Join(dir, "link")))
	got, err := s.TaskLogicalBytesContext(t.Context(), id)
	if err != nil || got != 123 {
		t.Fatalf("logical bytes = %d, %v; want 123", got, err)
	}
	if _, err = s.TaskLogicalBytesContext(t.Context(), "../escape"); err == nil {
		t.Fatal("an invalid task ID was measured")
	}
}
