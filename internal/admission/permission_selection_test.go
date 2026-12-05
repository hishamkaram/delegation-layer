package admission

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestAutoPermissionDefaultRefusesUnsupportedModeBeforePreparation(t *testing.T) {
	catalog, err := provider.NewCatalog(codex.ReviewRegistration())
	if err != nil {
		t.Fatal(err)
	}
	_, err = SelectAutoProvider(StaticOptions{Catalog: catalog}, "", "", "", "", task.TaskConfig{Budget: "1s", PermissionIntent: &task.PermissionIntent{Policy: "gateway-v2"}}, []byte("review"), policy.BudgetIntent(0))
	var refusal *provider.UnsupportedPermissionError
	if !errors.As(err, &refusal) || refusal.Requested != "unrestricted" || !slices.Equal(refusal.Supported, []string{"read-only"}) {
		t.Fatalf("auto lost Native intent/actionable refusal: %v", err)
	}
}

func TestContinuationPreservesExplicitDeviceConstraint(t *testing.T) {
	predecessor := &task.ConnectorContext{RootToken: "root", Project: task.DirectoryIdentity{Kind: task.PathDirectoryBinding, Path: "/saved"}, DevicePath: &task.DevicePathConstraint{Version: 1}}
	inherited, err := ContinuationConnectorContext(predecessor, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inherited.DevicePath == predecessor.DevicePath || inherited.DevicePath == nil || *inherited.DevicePath != *predecessor.DevicePath {
		t.Fatal("continuation did not retain detached device context")
	}
	narrowed := predecessor.Clone()
	narrowed.DevicePath = nil
	if _, err = ContinuationConnectorContext(predecessor, narrowed); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatal("continuation changed immutable device constraint", err)
	}
}
