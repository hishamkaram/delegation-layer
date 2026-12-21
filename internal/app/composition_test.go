package app_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/admission"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/composition"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/healthy"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/inspection"

	"github.com/hishamkaram/delegation-layer/internal/app"
)

func TestGatewayUpgradeNativeMaintenanceComposition(t *testing.T) {
	composition.NativeMaintenanceComposition(t, app.BindGatewayMaintenance)
}

func TestGatewayUpgradePreservesUninitializedNativeRoot(t *testing.T) {
	admission.PreservesUninitializedNativeRoot(t, app.BindGatewayMaintenance)
}

func TestGatewayUpgradeCompletesExistingInspectionGroup(t *testing.T) {
	inspection.CompletesExistingInspectionGroup(t)
}

func TestGatewayUpgradeReadiesCompletedCurrentGenerationAfterDaemonStop(t *testing.T) {
	inspection.ReadiesCompletedCurrentGenerationAfterDaemonStop(t, app.BindGatewayMaintenance)
}

func TestGatewayUpgradeFreshMaintenancePreservesHealthyNativeGeneration(t *testing.T) {
	healthy.FreshMaintenancePreservesHealthyNativeGeneration(t)
}
