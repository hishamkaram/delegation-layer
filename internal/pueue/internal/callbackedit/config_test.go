package callbackedit

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestInstalledCallbackConfigRetainsOtherManagedSettings(t *testing.T) {
	base := filepath.Join(testsupport.CanonicalTemp(t), "state", privatepath.SupervisorDirectory)
	original := []byte(strings.Replace(managedconfig.YAML(base, filepath.Join(base, "run", "pueue.sock")), "daemon:\n", "daemon:\n  compress_state_file: true\n", 1))
	runner := "/opt/selected version/delegate-run"
	changed, updated, err := InstalledCallback(original, base, runner)
	if err != nil || !updated {
		t.Fatalf("owned callback update: updated=%t err=%v", updated, err)
	}
	old := "  callback: " + strconv.Quote(terminalcallback.Legacy(base))
	callback, err := terminalcallback.Installed(filepath.Dir(base), runner)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(string(original), old, "  callback: "+strconv.Quote(callback), 1)
	if string(changed) != want {
		t.Fatal("callback conversion changed unrelated managed config bytes")
	}
	again, updated, err := InstalledCallback(changed, base, runner)
	if err != nil || updated || string(again) != string(changed) {
		t.Fatalf("callback update was not idempotent: changed=%t err=%v", updated, err)
	}
}
