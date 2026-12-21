package taskdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestRetentionObservationPortsCreateNothing(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	pending, err := s.PendingRetirementReclamationContext(t.Context())
	if err != nil || pending != 0 {
		t.Fatalf("pending = %d, %v", pending, err)
	}
	present, err := s.WorkspaceRegistryEntryExistsContext(t.Context(), "task-"+strings.Repeat("f", 32)+".json")
	if err != nil || present {
		t.Fatalf("absent registry entry = %t, %v", present, err)
	}
	for _, name := range []string{retentionpath.Directory, "workspace-registry"} {
		if _, statErr := os.Lstat(filepath.Join(s.Root, name)); !os.IsNotExist(statErr) {
			t.Fatalf("observation created %s: %v", name, statErr)
		}
	}
	testassert.Must(t, os.MkdirAll(retentionpath.Entry(s.Root, strings.Repeat("a", 32)), 0o700))
	if pending, err = s.PendingRetirementReclamationContext(t.Context()); err != nil || pending != 1 {
		t.Fatalf("pending = %d, %v; want 1", pending, err)
	}
	if _, err = s.WorkspaceRegistryEntryExistsContext(t.Context(), "../escape.json"); err == nil {
		t.Fatal("an invalid registry name was observed")
	}
}
