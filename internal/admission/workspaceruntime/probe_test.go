package workspaceruntime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scopefixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestWorkspaceRuntimeOpenSavedUsesSelectedScopeNotProcessEnvironment(t *testing.T) {
	base := supervisorfixturepaths.CanonicalTempDir(t)
	executable := filepath.Join(base, "pueue")
	if err := os.WriteFile(executable, []byte(scopefixture.TMPDIRProbeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(base, "pueue.json")
	admissionruntimefixture.WriteUncertainGroupSupervisorConfig(t, base, configPath, "scope", filepath.Join(base, "status.json"), filepath.Join(base, "status-after.json"))
	path := os.Getenv("PATH")
	bound, err := pueue.Bind(t.Context(), executable, configPath, pueue.Options{Environment: []string{"PATH=" + path}})
	if err != nil {
		t.Fatalf("bind probe supervisor: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := bound.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})

	selectedTmp, ambientTmp := filepath.Join(base, "selected-tmp"), filepath.Join(base, "ambient-tmp")
	t.Setenv("TMPDIR", ambientTmp)
	seen := filepath.Join(base, "tmpdir-seen")
	if err = os.Remove(seen); err != nil {
		t.Fatalf("clear bind-time probe: %v", err)
	}
	runtime := NewWorkspaceRuntime(supervisorconfiguration.AdmissionOptions{Environment: []string{"PATH=" + path, "TMPDIR=" + selectedTmp}})
	store, err := taskdir.InitStore(filepath.Join(base, "root"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	client, err := runtime.OpenSaved(t.Context(), store, bound.Binding(), infrabinding.SavedBindingSource{})
	if err != nil {
		t.Fatalf("open saved supervisor: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// The probe refuses every non-version command; only the launch environment it saw matters.
	if _, err = client.Snapshot(t.Context()); err == nil {
		t.Fatal("probe supervisor unexpectedly produced a queue snapshot")
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("probe was not launched: %v", err)
	}
	if string(got) != selectedTmp {
		t.Fatalf("supervisor control launched with TMPDIR=%q, want selected %q (ambient %q)", got, selectedTmp, ambientTmp)
	}
}
