package historicalcommand

import (
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
)

func RequireSuccessor(t *testing.T, files historicalpair.Files, wantAction string, stopped bool) {
	t.Helper()
	data, err := os.ReadFile(files.Commands)
	if err != nil {
		t.Fatal(err)
	}
	commands := string(data)
	if !strings.Contains(commands, "B status\n") {
		t.Fatalf("operation did not reach successor client B: %q", commands)
	}
	if strings.Contains(commands, "A ") {
		t.Fatalf("operation invoked removed predecessor client A: %q", commands)
	}
	if wantAction != "" {
		if got := strings.Count(commands, "B "+wantAction+"\n"); got != 1 {
			t.Fatalf("operation used successor action %q %d times, want exactly once: %q", wantAction, got, commands)
		}
	}
	starts, err := os.ReadFile(files.Starts)
	if err != nil {
		t.Fatal(err)
	}
	wantStarts := 1
	if stopped {
		wantStarts = 2
	}
	if got := strings.Count(string(starts), "B\n"); got < wantStarts {
		t.Fatalf("successor daemon starts=%d, want at least %d; starts=%q", got, wantStarts, starts)
	}
}
