package daemonstop

import (
	"context"
	"errors"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

func Known(ctx context.Context, client *pueue.Client, reference processidentity.ProcessRef) error {
	present := false
	if reference != (processidentity.ProcessRef{}) {
		var err error
		present, err = processwatch.ProcessPresent(reference)
		if err != nil {
			return err
		}
	}
	if !present {
		observation, err := client.ObservePrivateEndpoint(ctx)
		if err != nil || observation.State() != pueue.PrivateEndpointAbsent {
			return errors.Join(errors.New("pending endpoint absence is unverified"), err)
		}
		return nil
	}
	snapshot, err := client.Snapshot(ctx)
	if err != nil || supervisormaintenance.QueueActivity(snapshot.Jobs) != "none" {
		return errors.Join(supervisormaintenance.ErrRuntimeQuiescenceBusy, err)
	}
	if err = client.Shutdown(ctx); err != nil {
		return err
	}
	if err = client.WaitUnavailable(ctx); err != nil {
		return err
	}
	return processwatch.WaitProcessAbsent(ctx, reference)
}

func Published(locked context.Context, client *pueue.Client) error {
	snapshot, shutdownErr := client.Snapshot(locked)
	if shutdownErr == nil && supervisormaintenance.QueueActivity(snapshot.Jobs) != "none" {
		shutdownErr = supervisormaintenance.ErrRuntimeQuiescenceBusy
	}
	if shutdownErr == nil {
		shutdownErr = client.Shutdown(locked)
	}
	if shutdownErr == nil {
		shutdownErr = client.WaitUnavailable(locked)
	}
	return shutdownErr
}
