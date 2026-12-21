package failure_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestPublicErrorNamesNoVerdictOverAFailedProof(t *testing.T) {
	proofFailure := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected barrier failure"))
	for cause, verdict := range map[error]string{
		task.ErrRequestConflict:                        "gateway_source_conflict",
		taskfault.ErrIdentityMismatch:                  "native_context_changed",
		deviceclient.ErrConflict:                       "gateway_connection_conflict",
		deviceclient.ErrMigrationRequired:              "migration_required",
		nativeupgrade.ErrInstallationMigrationRequired: "migration_required",
		deviceclient.ErrMigrationAcceptanceRequired:    "migration_acceptance_required",
	} {
		if failure, _, _ := failure.Project(cause); failure != verdict {
			t.Fatalf("proven %v = %s, want %s", cause, failure, verdict)
		}
		if failure, _, _ := failure.Project(errors.Join(cause, proofFailure)); failure == verdict {
			t.Fatalf("unproven %v = %s, want no verdict", cause, failure)
		}
	}
}
