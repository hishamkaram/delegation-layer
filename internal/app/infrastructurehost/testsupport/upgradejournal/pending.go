package upgradejournal

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Predecessor(t *testing.T, binding supervisorref.SupervisorRef) processidentity.ProcessRef {
	t.Helper()
	pidText := strings.TrimSpace(string(testfile.Read(t, filepath.Join(filepath.Dir(binding.ConfigPath), "run", "pueue.pid"))))
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatal(err)
	}
	// A deliberately different fixture incarnation can be observed absent, but
	// it still cannot bypass the unresolved Wait port or gain Start permission.
	predecessor, err := processidentity.NewProcessRef(pid, "fixture-recorded-predecessor")
	if err != nil {
		t.Fatal(err)
	}
	return predecessor
}

// These are validated durable input fixtures for a resumed same-pair handoff.
// Production readers, transition code and the actual Host classifier own the
// behavior under test; these bytes grant no native closure or launch evidence.
func Pending(t *testing.T, pin taskdir.RootPin, binding supervisorref.SupervisorRef, predecessor processidentity.ProcessRef) upgradestate.UpgradeOperationID {
	t.Helper()
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	op := upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("7", 32))
	root := map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}
	ref := map[string]any{"operation_id": op}
	identity := map[string]any{"executable": binding.DaemonExecutable, "executable_identity": binding.ExecutableIdentity, "config_path": binding.ConfigPath, "config_digest": binding.ConfigDigest, "resolved_config_sha256": binding.ResolvedConfigSHA256, "endpoint": binding.Endpoint}
	drain := map[string]any{"root": root, "predecessor": binding, "operation_id": op, "mode": "operation_required", "phase": "migrating", "completion_authorization": ref, "migration_reference": ref, "selected_pair": map[string]any{"client_executable": binding.ClientExecutable, "daemon_executable": binding.DaemonExecutable}}
	generation := map[string]any{"operation_id": op, "root": root, "predecessor": binding, "mode": "operation_required", "target": binding, "legacy_boot_id": boot}
	migration := map[string]any{"schema_version": task.SchemaVersion, "legacy": identity, "successor": identity, "legacy_pid": predecessor.PID(), "legacy_process_start": predecessor.StartToken(), "legacy_shutdown_requested": true, "legacy_shutdown_dispatched": true, "upgrade_generation": generation}
	err = pueue.WithExistingBootstrapLockContext(t.Context(), pin.Root(), func(context.Context) error {
		for name, record := range map[string]any{"bootstrap.pending": map[string]any{"schema_version": task.SchemaVersion, "drain_v1": drain}, "migration.json": migration} {
			data, marshalErr := controlrecord.MarshalCanonical(record)
			if marshalErr != nil {
				return marshalErr
			}
			testfile.Write(t, filepath.Join(filepath.Dir(binding.ConfigPath), name), data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observed, found, err := upgradeview.Observe(t.Context(), pin, op)
	if err != nil || !found || observed.Phase != upgradestate.UpgradeMigrating {
		t.Fatalf("invalid resumed upgrade fixture: found=%t observation=%+v err=%v", found, observed, err)
	}
	phase, found, err := generationhistory.ObservePrivateMigrationPhase(pin.Root())
	if err != nil || !found || phase != generationhistory.PrivateMigrationPredecessorShutdownDispatched {
		t.Fatalf("invalid dispatched migration fixture: phase=%s found=%t err=%v", phase, found, err)
	}
	return op
}
