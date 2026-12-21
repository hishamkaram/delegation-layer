package provider_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestUnsupportedPermissionIsTypedBeforePreparation(t *testing.T) {
	catalog, err := provider.NewCatalog(codex.ReviewRegistration())
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: cxcontract.ReviewProvider, Mode: "unrestricted", CanonicalCwd: "/project", RequestedConfig: taskrequest.TaskConfig{Permission: "unrestricted", Budget: "1s"}}
	err = catalog.ValidateRequest(request)
	var refused *providerpermission.UnsupportedPermissionError
	if !errors.As(err, &refused) || !errors.Is(err, providerpermission.ErrUnsupportedPermission) || !slices.Equal(refused.Supported, []string{"read-only"}) {
		t.Fatalf("lost actionable refusal: %v", err)
	}
}
