package diagnostic

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/observation"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/transport"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This later snapshot observes only the saved queue and maintenance evidence.
// Admission readiness and installation preparation are independent contracts.
func Diagnostic(ctx context.Context, store *taskdir.Store, lookup func() installation.ExecutableLookup, options pueue.Options) (result controlresponse.Envelope, code int, resultErr error) {
	response := supervisorview.New("status")
	control := response.SupervisorControl
	defer func() { control.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano) }()
	binding, found, err := bindingrecord.Read(store.Root)
	if err != nil {
		return supervisorview.Cause(response, "saved supervisor binding could not be inspected", err, 1)
	}
	if !found {
		return supervisorview.Cause(response, "saved supervisor binding is absent", pueue.ErrPrivateSupervisorNotInitialized, 1)
	}
	clientExecutable, daemonExecutable, err := installation.ResolvePrivateSupervisorExecutables(lookup())
	if err != nil {
		return supervisorview.Cause(response, "installed supervisor transport could not be inspected", err, 1)
	}
	client, err := transport.OpenClient(ctx, store, binding, clientExecutable, daemonExecutable, options)
	owner, err := supervisorclient.AcquireClient(client, err)
	cleanupCause := err
	defer func() {
		if closeErr := owner.CloseAfterPending(cleanupCause); closeErr != nil {
			resultErr = supervisorfailure.Public("supervisor diagnostic cleanup failed", errors.Join(resultErr, closeErr))
			code = 1
			control.MigrationReadiness = "unknown"
			control.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{Kind: "observation", ReasonCode: "observation_failed", NextAction: "stop_and_report"}
		}
	}()
	if err != nil {
		return supervisorview.Cause(response, "saved supervisor transport could not be inspected", err, 1)
	}
	if owner.Client() == nil {
		// The optional upgrade probe found no usable predecessor. Its queue
		// remains unknown; an empty snapshot would invent drain authority.
		control.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{Kind: "observation", ReasonCode: "predecessor_unavailable", NextAction: "stop_and_report"}
		return response, 0, nil
	}
	snapshot, err := owner.Client().Snapshot(ctx)
	cleanupCause = err
	if err != nil {
		return supervisorview.Cause(response, "saved supervisor queue could not be inspected", err, 1)
	}
	if err = observation.Observe(ctx, store, binding, snapshot.Jobs, control); err != nil {
		return supervisorview.Cause(response, "saved supervisor maintenance could not be inspected", err, 1)
	}
	return response, 0, nil
}
