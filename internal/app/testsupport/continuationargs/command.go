package continuationargs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
)

type Input struct {
	Root, Workspace, PredecessorID string
	Case                           recordedcase.Case
}

// Arguments is the public argv of entryPoint. A nonempty
// configPath is passed as an explicit --pueue-config.
func (f Input) Arguments(t *testing.T, entryPoint, configPath string) []string {
	t.Helper()
	args := []string{"--root", f.Root}
	if configPath != "" {
		args = append(args, "--pueue-config", configPath)
	}
	switch entryPoint {
	case "continue --task":
		return append(args, "continue", "--task", f.PredecessorID, "--budget", "1m", "--json")
	case "dispatch --resume-task":
		brief := filepath.Join(f.Workspace, "follow-up.md")
		if err := os.WriteFile(brief, []byte("continue the recorded provider session"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "dispatch", "--provider", f.Case.Provider, "--brief", brief, "--cwd", f.Workspace,
			"--resume-task", f.PredecessorID, "--permission", f.Case.Mode, "--budget", "1m0s", "--interactive=false", "--json")
		if f.Case.Model != "" {
			args = append(args, "--model", f.Case.Model)
		}
		return args
	default:
		t.Fatalf("unknown entry point %q", entryPoint)
		return nil
	}
}
