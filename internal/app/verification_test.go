package app

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification/replacement"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func openVerificationStore(root string) (*taskdir.Store, error) {
	return openStore(root, Dependencies{ResourceChecker: resourcecheck.Clear()}.storeDependencies(), false)
}

func TestWorkspaceVerificationUsesCapturedEnvironment(t *testing.T) {
	verification.WorkspaceVerificationUsesCapturedEnvironment(t, openVerificationStore)
}

func TestWorkspaceVerificationRelativeExplicitPathUsesCheckoutDirectory(t *testing.T) {
	verification.WorkspaceVerificationRelativeExplicitPathUsesCheckoutDirectory(t, openVerificationStore)
}

func TestWorkspaceVerificationMissingOrEmptyPathDoesNotInheritAmbient(t *testing.T) {
	verification.WorkspaceVerificationMissingOrEmptyPathDoesNotInheritAmbient(t, openVerificationStore)
}

func TestWorkspaceVerificationRelativeSearchRetainsErrDot(t *testing.T) {
	verification.WorkspaceVerificationRelativeSearchRetainsErrDot(t, openVerificationStore)
}

func TestWorkspaceVerificationDiagnosticSetupFailurePrecedesLookup(t *testing.T) {
	verification.WorkspaceVerificationDiagnosticSetupFailurePrecedesLookup(t, openVerificationStore)
}

func TestWorkspaceVerificationSelectedErrDotOptOutDoesNotSearchAmbientPath(t *testing.T) {
	verification.WorkspaceVerificationSelectedErrDotOptOutDoesNotSearchAmbientPath(t, openVerificationStore)
}

func TestFiniteCommandRootReplacementRefusesBeforeStart(t *testing.T) {
	replacement.RefusesBeforeStart(t, openVerificationStore)
}
