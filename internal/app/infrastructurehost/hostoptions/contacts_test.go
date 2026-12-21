package hostoptions_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func refusingCallbacks(t *testing.T) hostoptions.Callbacks {
	t.Helper()
	refuse := func(name string) error {
		t.Errorf("unexpected native callback %s", name)
		return errors.New("unexpected native callback: " + name)
	}
	return hostoptions.Callbacks{
		MaintenanceLaunch: func(context.Context, string, string, []string) error { return refuse("maintenance") },
		SuccessfulCleanup: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (pueue.PrivateQueueCleanupPlan, error) {
			return pueue.PrivateQueueCleanupPlan{}, refuse("cleanup")
		},
		TerminalEvidence: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			return refuse("evidence")
		},
		TerminalCustody: func(context.Context, string, supervisorref.SupervisorRef, pueue.PrivateTerminalCustodyScope) error {
			return refuse("custody")
		},
		MigrationAuthorization: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			return refuse("migration")
		},
	}
}
