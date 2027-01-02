package supervisorstatus_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/upgradejournal"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	rootfixture "github.com/hishamkaram/delegation-layer/internal/app/supervisorroot/testsupport"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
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

// retained writes what status finds in a root, such as an unfinished upgrade. The
// zero value leaves the root without a supervisor.
type retained func(t *testing.T, store *taskdir.Store)

// drainAs retains a prepared upgrade with another phase than draining.
func drainAs(edit string) retained {
	return func(t *testing.T, store *taskdir.Store) {
		t.Helper()
		predecessor, _ := generation.WriteUpgradeGeneration(t, store)
		generation.WriteUpgradeDrain(t, store, predecessor)
		rewriteUpgrade(t, store.Root, `"phase":"draining"`, edit)
	}
}

// startedMigration retains an upgrade that has asked the old supervisor to stop.
func startedMigration(t *testing.T, store *taskdir.Store) {
	t.Helper()
	predecessor, _ := generation.WriteUpgradeGeneration(t, store)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	process, err := processidentity.NewProcessRef(1<<22, "fixture-recorded-predecessor")
	if err != nil {
		t.Fatal(err)
	}
	upgradejournal.Pending(t, pin, predecessor, process)
}

// externalInspections retains inspections that use a supervisor outside the root.
func externalInspections(t *testing.T, store *taskdir.Store) {
	t.Helper()
	journal, err := inspectiongroup.OpenGroup(store, generation.GenerationBinding(filepath.Join(t.TempDir(), "external"), "external"))
	if err != nil {
		t.Fatal(err)
	}
	if err = journal.Close(); err != nil {
		t.Fatal(err)
	}
}

// unscannedRoot is a state root whose status runs no complete maintenance scan.
func unscannedRoot(t *testing.T, retain retained) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if retain != nil {
		retain(t, store)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "workspaces")
	if err = os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(folder, ".DS_Store"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// statusBesideEntry compares the replies before and after an entry that could
// be hidden work appears in a root that already holds a stray file.
func statusBesideEntry(t *testing.T, root string) (clean, named controlresponse.Envelope, code int) {
	t.Helper()
	clean, _ = publicStatus(t, root)
	if blocker := clean.SupervisorControl.FirstBlocker; blocker != nil && blocker.Entry != "" {
		t.Fatalf("a stray file is a blocker: %+v", blocker)
	}
	if err := os.Mkdir(filepath.Join(root, "workspaces", "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := rootfixture.Snapshot(t, root)
	named, code = publicStatus(t, root)
	rootfixture.RequireUnchanged(t, root, before)
	requireEntryBesideTheFacts(t, clean.SupervisorControl, named.SupervisorControl)
	return clean, named, code
}

func requireEntryBesideTheFacts(t *testing.T, was, control *controlresponse.SupervisorControl) {
	t.Helper()
	if control.FirstBlocker == nil || control.FirstBlocker.Entry != "workspaces/odd" || control.FirstBlocker.NextAction != "check_root" {
		t.Fatalf("blocker = %+v", control.FirstBlocker)
	}
	if control.MigrationReadiness != "unknown" || control.State != was.State || control.MigrationPhase != was.MigrationPhase {
		t.Fatalf("control = %+v after %+v", control, was)
	}
	if (control.Upgrade == nil) != (was.Upgrade == nil) || was.Upgrade != nil && control.Upgrade.OperationID != was.Upgrade.OperationID {
		t.Fatalf("upgrade = %+v after %+v", control.Upgrade, was.Upgrade)
	}
}

// Some replies come without a maintenance scan. Where the way forward runs one,
// status names the entry that will stop it, and keeps what it says about the
// upgrade.
func TestStatusNamesAnEntryWithoutAMaintenanceScan(t *testing.T) {
	for name, retain := range map[string]retained{
		"no supervisor":                     nil,
		"waiting for installation":          drainAs(`"phase":"awaiting_installation"`),
		"installed but not migrated":        drainAs(`"phase":"authorized","completion_authorization":{"operation_id":"upgrade-v1:99999999999999999999999999999999"}`),
		"unreachable supervisor in a drain": drainAs(`"phase":"draining"`),
	} {
		t.Run(name, func(t *testing.T) {
			root := unscannedRoot(t, retain)
			clean, named, code := statusBesideEntry(t, root)
			if code != 1 || named.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatalf("exit %d, next action %q", code, named.SupervisorControl.NextAction)
			}
			if !strings.Contains(named.Error, "workspaces/odd") || !strings.HasPrefix(named.Error, clean.Error) || strings.Contains(named.Error, root) {
				t.Fatalf("error = %q after %q", named.Error, clean.Error)
			}
		})
	}
}

// Some next steps list nothing, or may have done so for the last time. Status
// names the entry, but must not take away a step that still works.
func TestStatusKeepsANextStepThatWorksBesideAnEntry(t *testing.T) {
	for name, fixture := range map[string]struct {
		retain retained
		next   string
	}{
		"unfinished withdrawal":              {drainAs(`"phase":"abandoning"`), "repeat_abandon_upgrade"},
		"started migration":                  {startedMigration, "run_supervisor_ensure_owner"},
		"inspections still run elsewhere":    {externalInspections, "run_supervisor_migrate"},
		"managed by an installation upgrade": {drainAs(`"phase":"draining","coordinated":true`), "inspect_installation_upgrade"},
	} {
		t.Run(name, func(t *testing.T) {
			_, named, code := statusBesideEntry(t, unscannedRoot(t, fixture.retain))
			if code != 0 || named.Error != "" || named.SupervisorControl.NextAction != fixture.next {
				t.Fatalf("exit %d, error %q, next action %q", code, named.Error, named.SupervisorControl.NextAction)
			}
		})
	}
}
