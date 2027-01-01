package leaving

import (
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func TestOnlyAConfirmedChoiceStopsTheWait(t *testing.T) {
	var state State
	for _, key := range []string{"enter", "f", "esc", "enter", "f"} {
		if state.Key(key) || state.Forced() {
			t.Fatalf("%s ended the wait", key)
		}
	}
	if text := state.View([]session.Operation{{Reference: session.Reference{Description: "save"}}}, 80, 24); !strings.Contains(text, "save") || !strings.Contains(text, "Enter: force exit") {
		t.Fatal(text)
	}
	if !state.Key("enter") || !state.Forced() {
		t.Fatal("the confirmed choice did not end the wait")
	}
}
