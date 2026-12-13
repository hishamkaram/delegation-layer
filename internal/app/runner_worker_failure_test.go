package app

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

const lifetimeWorkerDiagnosticMarker = "delegate: lifetime worker failed: causes="

// A lifetime worker that fails before its provider starts leaves only the
// supervisor log as evidence. The worker adds one line naming its causes by
// code-owned identity, so the log attributes the failure without error text.
func TestLifetimeWorkerFailureRecordsPrivateCause(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	missingRoot := filepath.Join(base, lifetimeGuardianSecretSentinel)
	var stdout, stderr bytes.Buffer
	parsed := runnerArguments{Root: missingRoot, TaskID: strings.Repeat("e", 32), Supervised: true, LifetimeChild: true}
	if code := runRunnerOutput(parsed, &stdout, &stderr, Dependencies{}.normalized()); code == 0 {
		t.Fatalf("worker on a missing root succeeded; stderr = %q", stderr.String())
	}
	var diagnostics []string
	for line := range strings.Lines(stderr.String()) {
		if _, causes, found := strings.Cut(line, lifetimeWorkerDiagnosticMarker); found {
			diagnostics = append(diagnostics, causes)
		}
	}
	if len(diagnostics) != 1 || diagnostics[0] == "\n" {
		t.Fatalf("worker diagnostics = %q, want one line naming causes; stderr = %q", diagnostics, stderr.String())
	}
	if strings.Contains(diagnostics[0], lifetimeGuardianSecretSentinel) || strings.Contains(diagnostics[0], base) {
		t.Fatalf("worker diagnostic disclosed error text: %q", diagnostics[0])
	}
}

// Only the guardian-supervised lifetime worker writes the diagnostic; other
// runner modes keep their existing output.
func TestNonLifetimeRunnerFailureHasNoWorkerDiagnostic(t *testing.T) {
	var stdout, stderr bytes.Buffer
	parsed := runnerArguments{Root: filepath.Join(t.TempDir(), "missing"), TaskID: strings.Repeat("e", 32)}
	if code := runRunnerOutput(parsed, &stdout, &stderr, Dependencies{}.normalized()); code == 0 {
		t.Fatal("runner on a missing root succeeded")
	}
	if strings.Contains(stderr.String(), lifetimeWorkerDiagnosticMarker) {
		t.Fatalf("non-lifetime runner wrote the worker diagnostic: %q", stderr.String())
	}
}
