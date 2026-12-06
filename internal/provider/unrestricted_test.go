package provider_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestUnsupportedPermissionIsTypedBeforePreparation(t *testing.T) {
	catalog, err := provider.NewCatalog(codex.ReviewRegistration())
	if err != nil {
		t.Fatal(err)
	}
	request := task.TaskRecord{Provider: codex.ReviewProvider, Mode: "unrestricted", CanonicalCwd: "/project", RequestedConfig: task.TaskConfig{Permission: "unrestricted", Budget: "1s"}}
	err = catalog.ValidateRequest(request)
	var refused *provider.UnsupportedPermissionError
	if !errors.As(err, &refused) || !errors.Is(err, provider.ErrUnsupportedPermission) || !slices.Equal(refused.Supported, []string{"read-only"}) {
		t.Fatalf("lost actionable refusal: %v", err)
	}
}
