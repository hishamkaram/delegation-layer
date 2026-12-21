package generationrecord

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgen "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type DaemonIdentity struct {
	Executable           string                          `json:"executable"`
	SHA256               string                          `json:"sha256,omitempty"`
	ExecutableIdentity   execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
	ConfigPath           string                          `json:"config_path,omitempty"`
	ConfigDigest         string                          `json:"config_digest,omitempty"`
	ResolvedConfigSHA256 string                          `json:"resolved_config_sha256,omitempty"`
	Endpoint             string                          `json:"endpoint,omitempty"`
}

// This DTO reads current migration output in historical-recovery scenarios.
// Frozen older-reader compatibility is checked separately by the migration codec.
type MigrationRecord struct {
	SchemaVersion              int            `json:"schema_version"`
	Legacy                     DaemonIdentity `json:"legacy"`
	Successor                  DaemonIdentity `json:"successor"`
	LegacyPID                  int            `json:"legacy_pid,omitempty"`
	LegacyProcessStart         string         `json:"legacy_process_start,omitempty"`
	LegacyShutdownRequested    bool           `json:"legacy_shutdown_requested,omitempty"`
	LegacyShutdownDispatched   bool           `json:"legacy_shutdown_dispatched,omitempty"`
	LegacyShutdownAcknowledged bool           `json:"legacy_shutdown_acknowledged,omitempty"`
	LegacyStopped              bool           `json:"legacy_stopped,omitempty"`
}

type MigrationHistory struct {
	SchemaVersion int               `json:"schema_version"`
	Migrations    []MigrationRecord `json:"migrations"`
}

type BindingRecord struct {
	SchemaVersion int                         `json:"schema_version"`
	Binding       supervisorref.SupervisorRef `json:"binding"`
}

func Resolve(t *testing.T, store *taskdir.Store, saved supervisorref.SupervisorRef) (supervisorgen.Generation, error) {
	t.Helper()
	var resolution supervisorgen.Generation
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		var resolveErr error
		resolution, resolveErr = supervisorgen.ResolveGenerationWithLock(ctx, store, saved)
		return resolveErr
	})
	return resolution, err
}

func WriteGroup(t *testing.T, store *taskdir.Store, supervisor supervisorref.SupervisorRef) {
	t.Helper()
	group := grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		Supervisor:    supervisor,
		Name:          (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(),
		ParallelTasks: 1,
	}
	control, err := store.OpenInspectionGroup(true)
	if err != nil {
		t.Fatal(err)
	}
	created, putErr := control.Put("request.json", group)
	closeErr := control.Close()
	if putErr != nil {
		t.Fatal(putErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !created {
		t.Fatal("inspection group fixture was not created")
	}
}

func WritePrivate(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	publication, err := controlrecord.MarshalCanonical(BindingRecord{SchemaVersion: task.SchemaVersion, Binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	// Historical canonical DATA fixture, no native publication permission.
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error {
		file, openErr := os.OpenFile(filepath.Join(base, "supervisor.identity.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr != nil {
			return openErr
		}
		_, writeErr := file.Write(publication)
		return errors.Join(writeErr, file.Close())
	})
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found || got != binding {
		t.Fatalf("historical binding readback differs: found=%t err=%v", found, err)
	}
	identity := IdentityFor(binding)
	data, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(base, "daemon.identity.json"), data, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	complete, err := generationhistory.Complete(store.Root, binding)
	if err != nil || !complete {
		t.Fatalf("private generation fixture is incomplete: complete=%t err=%v", complete, err)
	}
}

func WriteHistory(t *testing.T, store *taskdir.Store, legacy, successor supervisorref.SupervisorRef) {
	t.Helper()
	history := MigrationHistory{
		SchemaVersion: task.SchemaVersion,
		Migrations: []MigrationRecord{{
			SchemaVersion: task.SchemaVersion,
			Legacy:        IdentityFor(legacy),
			Successor:     IdentityFor(successor),
			LegacyPID:     101,
			LegacyStopped: true,
		}},
	}
	data, err := controlrecord.MarshalCanonical(history)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	if err := os.WriteFile(filepath.Join(base, "migration-history.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func IdentityFor(binding supervisorref.SupervisorRef) DaemonIdentity {
	return DaemonIdentity{
		Executable:           binding.DaemonExecutable,
		SHA256:               binding.DaemonSHA256,
		ExecutableIdentity:   binding.ExecutableIdentity,
		ConfigPath:           binding.ConfigPath,
		ConfigDigest:         binding.ConfigDigest,
		ResolvedConfigSHA256: binding.ResolvedConfigSHA256,
		Endpoint:             binding.Endpoint,
	}
}
