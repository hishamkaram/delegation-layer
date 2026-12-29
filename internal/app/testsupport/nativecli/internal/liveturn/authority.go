package liveturn

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func AssertRootGuard(t *testing.T, fixture Host, taskID, marker string, replace func()) {
	t.Helper()
	live := &Turn{fixture: fixture, taskID: taskID, evidenceDir: t.TempDir(), state: runtimeRestartLiveCodexCreated}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	assertRuntimeRestartLiveCodexOriginalRoot(t, ctx, live, marker)

	replace()
	if _, _, err := live.readClosure(ctx); err == nil {
		t.Error("same open task ID in a foreign root supplied closure evidence")
	}
	if err := live.Close(t, ctx); err == nil {
		t.Error("foreign task root supplied cancellation authority")
	}
	if _, _, err := live.command(ctx, "", "cancel", live.taskID); err == nil {
		t.Error("live control command accepted a foreign root before its effect")
	}
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("foreign-root refusal occurred after cancellation/control was invoked: %v", err)
	}
}

func assertRuntimeRestartLiveCodexOriginalRoot(t *testing.T, ctx context.Context, live *Turn, marker string) {
	t.Helper()
	evidence, closure, err := live.readClosure(ctx)
	if err != nil || !evidence.Exists || evidence.TaskID != live.taskID || closure.Closed() {
		t.Fatalf("original open-task owner could not read its canonical evidence: %v", err)
	}
	response, code, err := live.command(ctx, "", "status", live.taskID)
	if err != nil || code != 0 || !live.matchesTask(response) {
		t.Fatalf("original task root could not invoke bounded control: exit=%d err=%v", code, err)
	}
	if data, readErr := os.ReadFile(marker); readErr != nil || string(data) != "status\n" {
		t.Fatalf("positive control did not prove its finite command invocation: %v", readErr)
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
}
