package selection

import (
	"errors"
	"slices"
	"testing"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func TestAutoPermissionDefaultRefusesUnsupportedModeBeforePreparation(t *testing.T) {
	catalog, err := provider.NewCatalog(codex.ReviewRegistration())
	if err != nil {
		t.Fatal(err)
	}
	_, err = SelectAutoProvider(admissionstatic.StaticOptions{Catalog: catalog}, "", "", "", "", taskrequest.TaskConfig{Budget: "1s", PermissionIntent: &taskpermission.PermissionIntent{Policy: "gateway-v2"}}, []byte("review"), policy.BudgetIntent(0))
	var refusal *providerpermission.UnsupportedPermissionError
	if !errors.As(err, &refusal) || refusal.Requested != "unrestricted" || !slices.Equal(refusal.Supported, []string{"read-only"}) {
		t.Fatalf("auto lost Native intent/actionable refusal: %v", err)
	}
}
