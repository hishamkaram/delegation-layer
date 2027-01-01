package failure_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Only the Gateway's own profile owner knows that a profile is absent. Another
// missing file, such as a state root, never tells a person to connect.
func TestAnotherMissingFileIsNotAMissingProfile(t *testing.T) {
	_, absent := deviceclient.GetAccessPolicy(t.Context(), filepath.Join(t.TempDir(), "none"))
	if got, _, _ := failure.Project(absent); got != failure.NotConnected {
		t.Fatalf("absent profile = %s", got)
	}
	_, missing := os.Stat(filepath.Join(t.TempDir(), "none"))
	if got, next, _ := failure.Project(missing); got != "gateway_operation_failed" || next != "inspect_same_profile" {
		t.Fatalf("another missing file = %s, %s", got, next)
	}
}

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
