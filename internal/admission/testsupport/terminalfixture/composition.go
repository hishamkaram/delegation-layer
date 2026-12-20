package terminalfixture

import (
	"sync/atomic"
	"testing"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"
)

func NewSupervisor(t *testing.T, store *taskdir.Store) (*pueue.Client, *atomic.Int32) {
	t.Helper()
	return admissionsupervisorfixture.NewTerminalEventInspectionSupervisor(t, store, admissionterminal.TerminalEvidence{})
}

func NewSupervisorWithEnvironment(t *testing.T, store *taskdir.Store, extraEnvironment ...string) (*pueue.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	return admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithEnvironment(t, store, admissionterminal.TerminalEvidence{}, extraEnvironment...)
}

func NewCleanupSupervisor(t *testing.T, store *taskdir.Store) (*pueue.Client, string, string) {
	t.Helper()
	return admissionsupervisorfixture.NewTerminalInspectionCleanupSupervisor(t, store, admissionterminal.TerminalEvidence{})
}

func NewCleanup() *supervisorcleanup.Cleanup {
	return supervisorcleanup.NewCleanup(admissionterminal.TerminalEvidence{}, workspacesupervisor.InspectPrivateOperation)
}
