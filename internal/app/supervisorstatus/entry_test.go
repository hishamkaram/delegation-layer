package supervisorstatus_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	rootfixture "github.com/hishamkaram/delegation-layer/internal/app/supervisorroot/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// rewriteUpgrade changes one field of the retained upgrade record.
func rewriteUpgrade(t *testing.T, root, old, changed string) {
	t.Helper()
	path := filepath.Join(root, ".supervisor", "bootstrap.pending")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(data, []byte(old)) != 1 {
		t.Fatalf("record %s holds no single %s", data, old)
	}
	if err = os.WriteFile(path, bytes.Replace(data, []byte(old), []byte(changed), 1), 0o600); err != nil {
		t.Fatal(err)
	}
}

func publicStatus(t *testing.T, root string) (controlresponse.Envelope, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"supervisor", "status", "--root", root, "--json"}, &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("status = %q, %q: %v", stdout.String(), stderr.String(), err)
	}
	if response.SupervisorControl == nil {
		t.Fatalf("status without supervisor facts: %s", stdout.String())
	}
	return response, code
}

// unscannedRoot is a state root whose status runs no complete maintenance scan.
// edit, if any, sets the retained upgrade record that status finds.
func unscannedRoot(t *testing.T, retained bool, edit string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if retained {
		predecessor, _ := generation.WriteUpgradeGeneration(t, store)
		generation.WriteUpgradeDrain(t, store, predecessor)
		rewriteUpgrade(t, root, `"phase":"draining"`, edit)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "workspaces")
	if err = os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(folder, ".DS_Store"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// Some replies come without a maintenance scan. The next step of a retained
// upgrade runs that scan, so status names the entry that will stop it, and
// keeps what it says about the upgrade.
func TestStatusNamesAnEntryWithoutAMaintenanceScan(t *testing.T) {
	for name, fixture := range map[string]struct {
		retained bool
		edit     string
	}{
		"no supervisor":                      {},
		"waiting for installation":           {true, `"phase":"awaiting_installation"`},
		"abandoning":                         {true, `"phase":"abandoning"`},
		"managed by an installation upgrade": {true, `"phase":"draining","coordinated":true`},
		"unreachable supervisor in a drain":  {true, `"phase":"draining"`},
	} {
		t.Run(name, func(t *testing.T) {
			root := unscannedRoot(t, fixture.retained, fixture.edit)
			clean, _ := publicStatus(t, root)
			if blocker := clean.SupervisorControl.FirstBlocker; blocker != nil && blocker.Entry != "" {
				t.Fatalf("a stray file is a blocker: %+v", blocker)
			}
			if err := os.Mkdir(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
				t.Fatal(err)
			}
			before := rootfixture.Snapshot(t, root)
			named, code := publicStatus(t, root)
			rootfixture.RequireUnchanged(t, root, before)
			requireEntryBesideTheReply(t, clean, named, code)
			if strings.Contains(named.Error, root) {
				t.Fatalf("error = %q exposes the state root", named.Error)
			}
		})
	}
}

func requireEntryBesideTheReply(t *testing.T, clean, named controlresponse.Envelope, code int) {
	t.Helper()
	was, control := clean.SupervisorControl, named.SupervisorControl
	if code != 1 || control.FirstBlocker == nil || control.FirstBlocker.Entry != "workspaces/odd" || control.FirstBlocker.NextAction != "check_root" {
		t.Fatalf("exit %d, blocker %+v", code, control.FirstBlocker)
	}
	if control.NextAction != "stop_and_report" || control.MigrationReadiness != "unknown" || control.State != was.State || control.MigrationPhase != was.MigrationPhase {
		t.Fatalf("control = %+v after %+v", control, was)
	}
	if !strings.Contains(named.Error, "workspaces/odd") || !strings.HasPrefix(named.Error, clean.Error) {
		t.Fatalf("error = %q after %q", named.Error, clean.Error)
	}
	if (control.Upgrade == nil) != (was.Upgrade == nil) || was.Upgrade != nil && control.Upgrade.OperationID != was.Upgrade.OperationID {
		t.Fatalf("upgrade = %+v after %+v", control.Upgrade, was.Upgrade)
	}
}
