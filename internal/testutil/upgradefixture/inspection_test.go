package main

import (
	"path/filepath"
	"strings"
	"testing"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func fixtureInspectionOperation(t *testing.T) (*taskdir.Store, *inspectionop.Operation) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("fixture config"))
	binding := supervisorref.SupervisorRef{
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		ClientExecutable:   filepath.Join(workspace, "pueue"), DaemonExecutable: filepath.Join(workspace, "pueued"),
		ConfigPath: supervisorroot.ConfigPath(store.Root), ConfigDigest: digest, ResolvedConfigSHA256: digest,
		Endpoint: "unix:" + filepath.Join(workspace, "fixture.sock"), ObservedVersion: pueuefixture.FixtureVersion,
	}
	op, err := openFixtureInspection(t.Context(), store, workspace, strings.Repeat("a", 32), filepath.Join(workspace, "helper"), filepath.Join(workspace, "sleep"), binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := op.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, op
}

func TestFixtureInspectionAdmissionUsesRuntimeCapabilityContract(t *testing.T) {
	store, op := fixtureInspectionOperation(t)
	saved := op.Request()
	if saved.Group != "default" || saved.Binding.DefinitionRevision != providercontract.RuntimeInspectionRevision || saved.Binding.CapabilitySHA256 == "" {
		t.Fatalf("fixture lost runtime capability binding: group=%q revision=%q", saved.Group, saved.Binding.DefinitionRevision)
	}
	loadedOp, err := inspectionop.LoadOperationContext(t.Context(), store, saved.IdentityID())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := loadedOp.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if loadedOp.Request().Binding.CapabilitySHA256 != saved.Binding.CapabilitySHA256 {
		t.Fatal("saved runtime capability digest changed")
	}
}
