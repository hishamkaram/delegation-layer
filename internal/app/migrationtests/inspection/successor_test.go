package inspection

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestEnsureInspectionGroupReportsExternalMigrationUnsupported(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	legacy, _, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	current, _, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	group, err := inspectiongroup.OpenGroup(store, legacy.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	err = supervisorgroup.EnsureInspectionGroupWithMigration(store, current, time.Second, true)
	if !errors.Is(err, grouprecord.ErrGroupMigrationUnsupported) {
		t.Fatalf("external supervisor mismatch error=%v, want unsupported migration", err)
	}
}

func TestEnsureInspectionGroupUsesPublishedSuccessorGeneration(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	legacy, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	current, currentLog, currentGroupDone := runtimefixture.NewUncertainGroupSupervisorWithConfigAndTimeout(
		t,
		store.RootID,
		supervisorroot.ConfigPath(store.Root),
		15*time.Second,
	)
	legacyGroup := grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		Supervisor:    legacy.Binding(),
		Name:          (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(),
		ParallelTasks: 1,
	}
	group, err := inspectiongroup.OpenGroup(store, legacy.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	successor := legacyGroup
	successor.Supervisor = current.Binding()
	groupmigration.Publish(t, store, legacyGroup, successor)
	statusPath := filepath.Join(filepath.Dir(currentLog), "status.json")
	status := []byte(`{"tasks":{},"groups":{"delegation-inspection-` + store.RootID + `":{"status":"Running","parallel_tasks":1}}}`)
	if err = os.WriteFile(statusPath, status, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = supervisorgroup.EnsureInspectionGroupWithMigration(store, current, 15*time.Second, false); err != nil {
		t.Fatalf("published successor generation was not reopened: %v", err)
	}
	if _, err = os.Stat(currentGroupDone); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published successor generation was recreated: %v", err)
	}
}

func TestMigrateInspectionGroupRetiresOlderRecoveryAlias(t *testing.T) {
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	legacySupervisor, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	privateBase := filepath.Join(store.Root, ".supervisor")
	// A one-byte socket directly under the private base fits wherever the
	// runtime can bind its own endpoint, under either socket layout.
	shared := map[string]any{
		"host":                    "127.0.0.1",
		"port":                    "6924",
		"pueue_directory":         filepath.Join(privateBase, "data"),
		"runtime_directory":       filepath.Join(privateBase, "run"),
		"use_unix_socket":         true,
		"unix_socket_path":        filepath.Join(privateBase, "a"),
		"unix_socket_permissions": 448,
		"alias_file":              filepath.Join(privateBase, "aliases.yml"),
		"pid_path":                filepath.Join(privateBase, "run", "pueue.pid"),
		"shared_secret_path":      filepath.Join(privateBase, "data", "shared_secret"),
		"daemon_cert":             filepath.Join(privateBase, "data", "certs", "daemon.cert"),
		"daemon_key":              filepath.Join(privateBase, "data", "certs", "daemon.key"),
	}
	config, err := json.Marshal(map[string]any{
		"shared": shared,
		"daemon": map[string]any{"shell_command": []string{"/bin/sh", "-c", "{{ pueue_command_string }}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(supervisorroot.ConfigPath(store.Root), config, 0o600); err != nil {
		t.Fatal(err)
	}
	environment := append(
		os.Environ(),
		"FAKE_LOG="+logPath,
		"FAKE_STATUS="+filepath.Join(filepath.Dir(logPath), "status.json"),
		"FAKE_AFTER="+filepath.Join(filepath.Dir(logPath), "status-after.json"),
		"FAKE_DONE="+filepath.Join(filepath.Dir(logPath), "group-done"),
	)
	legacySupervisor, err = pueue.Bind(t.Context(), legacySupervisor.Binding().ClientExecutable, supervisorroot.ConfigPath(store.Root), componentfixture.PublicationOptions(t, store.Root, owner, pueue.Options{Environment: environment, ObservationTimeout: 3 * time.Second}))
	owner.OwnClient(legacySupervisor, err)
	if err != nil {
		t.Fatal(err)
	}
	legacy := grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		Supervisor:    legacySupervisor.Binding(),
		Name:          (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(),
		ParallelTasks: 1,
	}
	group, err := inspectiongroup.OpenGroup(store, legacy.Supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	successor := legacy
	successor.Supervisor.Endpoint += ".successor"
	groupmigration.Publish(t, store, legacy, successor)
	if err = pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		if persistErr := legacySupervisor.PersistPrivateRecoveryBinding(store.Root); persistErr != nil {
			return persistErr
		}
		return supervisorgroup.ReconcileStaleInspectionRecovery(t.Context(), store, legacySupervisor, successor)
	}); err != nil {
		t.Fatalf("stale published predecessor alias was not reconciled: %v", err)
	}
	if present, presentErr := recoveryalias.Present(store.Root); presentErr != nil || present {
		t.Fatalf("stale predecessor recovery alias remained: present=%v err=%v", present, presentErr)
	}
}

func TestRejectExternalInspectionMigrationRejectsExternalSuccessor(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	privateSupervisor, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	group, err := inspectiongroup.OpenGroup(store, privateSupervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	externalSupervisor, _, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	err = supervisorgroup.RejectExternalInspectionMigration(context.Background(), store, externalSupervisor)
	if !errors.Is(err, grouprecord.ErrGroupMigrationUnsupported) {
		t.Fatalf("external successor was accepted for a private inspection group: %v", err)
	}
}
