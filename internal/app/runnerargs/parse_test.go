package runnerargs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerArgumentValidationRejectsProviderArguments(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	id := strings.Repeat("b", 32)
	for _, args := range [][]string{
		{"--root", root, id, "provider-argv"},
		{"--root", root, "--json", id, id},
		{"--root", root + "/..", id},
	} {
		if _, err := Parse(args); err == nil {
			t.Fatalf("runner accepted unsafe arguments: %q", args)
		}
	}
	parsed, err := Parse([]string{"--root", root, "--inspection", "--supervised", id})
	if err != nil || !parsed.Inspection || !parsed.Supervised || parsed.TaskID != id {
		t.Fatalf("runner rejected supervised inspection arguments: parsed=%+v err=%v", parsed, err)
	}
	maintenance, err := Parse([]string{"--queue-maintenance", "--root", root})
	if err != nil || !maintenance.QueueMaintenance || maintenance.TaskID != "" {
		t.Fatalf("runner rejected queue maintenance arguments: parsed=%+v err=%v", maintenance, err)
	}
	for _, args := range [][]string{
		{"--queue-maintenance", "--root", root, id},
		{"--queue-maintenance", "--terminal-event", "--root", root, "--pueue-id", "7", "--exit-code", "0"},
		{"--queue-maintenance", "--json", "--root", root},
	} {
		if _, err = Parse(args); err == nil {
			t.Fatalf("runner accepted mixed queue maintenance arguments: %q", args)
		}
	}
}
