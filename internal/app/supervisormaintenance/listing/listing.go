// Package listing names an entry of the state root that stops supervisor
// commands, for replies that did not list the folders themselves.
package listing

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// Check lists the folders of work once. A root that another command holds and an
// observation that ran out of time say nothing about an entry, so they report
// nothing.
func Check(ctx context.Context, store *taskdir.Store) error {
	err := store.CheckListingsContext(ctx)
	if maintenance.MaintenanceBusy(err) || prooferr.ContextInterruptionOnly(err) {
		return nil
	}
	return err
}

// Beside adds a fault that Check found to a reply that failed first, and returns
// the failure of both. The reply keeps its next step, which answers the first
// failure. Any other fault than a refused entry adds no words, but stays in the
// error, because it can own a lease that the listing could not release.
func Beside(control *controlresponse.SupervisorControl, failure, found error) error {
	if entryrefusal.Of(found) == nil {
		return supervisorfailure.Fixed(failure.Error(), errors.Join(failure, found))
	}
	Name(control, found)
	return supervisorfailure.AfterDiagnostic(failure.Error(), failure, found)
}

// Name reports the fault that Check found as the first blocker. The listing did
// not finish, so whether a migration is clear is unknown.
func Name(control *controlresponse.SupervisorControl, found error) {
	control.MigrationReadiness = "unknown"
	control.FirstBlocker = maintenance.RuntimeMaintenanceBlocker(found, false)
}
