package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
)

func TestScavengerRespectsActiveRecords(t *testing.T) {
	tmpDir := t.TempDir()
	s, sErr := InitStore(filepath.Join(tmpDir, "store"))
	if sErr != nil {
		t.Fatal(sErr)
	}
	defer storefixture.Close(t, s)

	taskDir := filepath.Join(s.Root, "tasks", "0123456789abcdef0123456789abcdef")
	if dirErr := os.MkdirAll(taskDir, 0o700); dirErr != nil {
		t.Fatal(dirErr)
	}

	// Create valid records and locks
	realFiles := []string{
		"task.json",
		"meta.json",
		"brief.md",
		"submit.json",
		"provider.start",
		"result.txt",
		"outcome.json",
		".admission.lock",
		".run.lock",
	}
	for _, name := range realFiles {
		p := filepath.Join(taskDir, name)
		if wErr := os.WriteFile(p, []byte("real content"), 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}

	// Create abandoned stage files
	abandonedStage := filepath.Join(taskDir, "stage.0123456789abcdef0123456789abcdef.tmp")
	if wErr := os.WriteFile(abandonedStage, []byte("stage content"), 0o600); wErr != nil {
		t.Fatal(wErr)
	}
	unrelatedFile := filepath.Join(taskDir, "other.tmp")
	if wErr := os.WriteFile(unrelatedFile, []byte("other"), 0o600); wErr != nil {
		t.Fatal(wErr)
	}

	// Run scavenger
	cleaned, scavErr := s.Scavenge()
	if scavErr != nil {
		t.Fatalf("Scavenge failed: %v", scavErr)
	}
	if cleaned != 1 {
		t.Errorf("expected 1 cleaned file, got %d", cleaned)
	}

	// Abandoned stage file is removed
	if _, statErr := os.Stat(abandonedStage); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected abandoned stage to be removed")
	}

	// Unrelated and real files are preserved
	if _, statErr := os.Stat(unrelatedFile); statErr != nil {
		t.Errorf("unrelated file should be preserved")
	}
	for _, name := range realFiles {
		if _, statErr := os.Stat(filepath.Join(taskDir, name)); statErr != nil {
			t.Errorf("authoritative file %s must be preserved", name)
		}
	}
}
