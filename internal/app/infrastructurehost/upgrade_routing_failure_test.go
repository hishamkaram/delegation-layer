package infrastructurehost

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestUpgradeClientRoutingPrecontactFailure(t *testing.T) {
	_, err := (Routing{}).UpgradeOwn(t.Context(), nil, infrastructure.LaunchContext{}, infrastructure.UpgradeRequest{}, false)
	var failure *infrastructure.UpgradeClientFailureError
	if !errors.As(err, &failure) || failure.Phase != infrastructure.UpgradeClientPrepare || failure.Step != infrastructure.UpgradeClientRecords || failure.OutcomeUnknown || !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("lost precontact failure: %v", err)
	}
}

func TestUpgradeClientRoutingRetainsCleanupAuthority(t *testing.T) {
	store := supervisorfixture.NewInspectionStore(t)
	original := &infrastructureRoutingCleanupError{resources: &infrastructureRoutingResources{target: store}, cause: errors.Join(context.Canceled, os.ErrPermission)}
	wrapped := infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientEstablishment, false, original)
	if !taskdir.CleanupRetainsStore(wrapped, store) || !infrastructureRoutingRetainsCleanup(wrapped) || !errors.Is(wrapped, context.Canceled) || !errors.Is(wrapped, os.ErrPermission) {
		t.Fatalf("metadata lost cleanup owner: %v", wrapped)
	}
	if !errors.Is(infrastructure.WrapUpgradeClientFailure(infrastructure.UpgradeClientPrepare, infrastructure.UpgradeClientOwnerProbe, false, wrapped), wrapped) {
		t.Fatal("outer routing degraded specific edge")
	}
}
