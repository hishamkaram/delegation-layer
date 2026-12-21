package admission

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

func TestPrivateAdmissionRejectsLogicalMigrationBeforeStartingSuccessor(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	legacy := current.Binding()
	legacy.Endpoint = "unix:/legacy-supervisor.sock"
	group, err := inspectiongroup.OpenGroup(store, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	err = supervisorprivateadmission.RejectPrivateAdmissionMigrationWithEndpointProof(context.Background(), store, current, true, false)
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("private logical drift was not blocked before startup: %v", err)
	}
}

func TestPrivateAdmissionRejectsUnreachableNoJournalSupervisorWithIdentity(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	if err := os.Remove(filepath.Join(filepath.Dir(logPath), "status.json")); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	identity, err := json.Marshal(map[string]string{"executable": "/usr/bin/true", "sha256": digest})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, ".supervisor", "daemon.identity.json"), identity, 0o600); err != nil {
		t.Fatal(err)
	}
	err = supervisorprivateadmission.RejectPrivateAdmissionMigrationWithEndpointProof(context.Background(), store, current, true, false)
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unreachable no-journal supervisor was allowed to start: %v", err)
	}
}

func TestPrivateAdmissionRejectsUnreachableNoJournalSupervisorWithoutIdentity(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	if err := os.Remove(filepath.Join(filepath.Dir(logPath), "status.json")); err != nil {
		t.Fatal(err)
	}
	err := supervisorprivateadmission.RejectPrivateAdmissionMigrationWithEndpointProof(context.Background(), store, current, true, false)
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unreachable pre-existing supervisor without identity was allowed to start: %v", err)
	}
}

func TestPrivateAdmissionAllowsFreshUnreachableSupervisorWithoutJournal(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	if err := os.Remove(filepath.Join(filepath.Dir(logPath), "status.json")); err != nil {
		t.Fatal(err)
	}
	if err := supervisorprivateadmission.RejectPrivateAdmissionMigrationWithEndpointProof(context.Background(), store, current, false, false); err != nil {
		t.Fatalf("fresh supervisor was incorrectly blocked before its first start: %v", err)
	}
}

func TestPrivateAdmissionAllowsIncompleteConfigOnlyBootstrap(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	if err := os.Remove(filepath.Join(filepath.Dir(logPath), "status.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root, ".supervisor", "bootstrap.pending"), []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := supervisorprivateadmission.RejectPrivateAdmissionMigrationWithEndpointProof(context.Background(), store, current, true, false); err != nil {
		t.Fatalf("incomplete private bootstrap was treated as an existing predecessor: %v", err)
	}
}
