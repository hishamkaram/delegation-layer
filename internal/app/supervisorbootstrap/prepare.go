package supervisorbootstrap

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Prepare establishes the first owner on the caller's resolved, opened root.
func Prepare(ctx context.Context, store *taskdir.Store, response controlresponse.Envelope, control supervisorcontrol.ControlRuntime) (controlresponse.Envelope, int, error) {
	client, err := control.PreparePrivateAdmission(ctx, store)
	if client != nil {
		err = errors.Join(err, client.Close())
	}
	response.RootID = store.RootID
	if err != nil {
		// Establishment failures carry the same supervisor control fields as
		// ensure-owner on an existing root.
		response.SupervisorControl = supervisorview.New("ensure-owner").SupervisorControl
		return supervisorview.Cause(response, "supervisor owner could not be established", err, 1)
	}
	response.Status = "owner_ready"
	return response, 0, nil
}
