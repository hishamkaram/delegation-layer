package foreground

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
)

func Serve(ctx context.Context, c selectedprofile.Profile, response gatewayreply.Response) (gatewayreply.Response, error) {
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	local, err := c.Inspect(startup)
	if err != nil {
		return response, errors.Join(err, foregroundstop.Interrupted(ctx, c, ""))
	}
	if c.HandoffOperation == "" && c.RegisterProfile != nil {
		if err = c.RegisterProfile(startup, local.DelegateRoot, c.Directory); err != nil {
			return response, err
		}
	}
	runtime, err := acquireRuntime(startup, c, local)
	contended := runtime == nil && deviceclient.IsBusy(err)
	if contended {
		runtime, err = retryHandoff(startup, c, local, err)
	}
	if err != nil {
		if runtime != nil {
			err = errors.Join(err, runtime.Close())
		}
		if canAwaitSelection(c, contended, err) {
			// A login manager can load the existing service before recovery.
			// Remain in its session, outside the profile lock and without an
			// SDK runtime, until the coordinator selects the executable.
			cancel()
			return response, awaitSelection(ctx, c, local)
		}
		return response, errors.Join(err, foregroundstop.Interrupted(ctx, c, local.DelegateRoot))
	}
	cancel()
	operation, err := run(ctx, local.DelegateRoot, c.Directory, runtime)
	if operation == "" {
		return response, err
	}
	c.HandoffOperation = operation
	if err == nil {
		err = awaitSelection(ctx, c, local)
	}
	return response, errors.Join(err, foregroundstop.Interrupted(ctx, c, local.DelegateRoot))
}

// A conflict on a retry can be a stop or an expired operation. Only an
// initial unbound start can wait for the coordinator to pick a release.
func canAwaitSelection(c selectedprofile.Profile, contended bool, err error) bool {
	return !contended && c.HandoffOperation == "" && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, activation.ErrConflict)
	})
}

// A coordinator poll or credential read can briefly hold the SDK identity.
// Wait outside the startup lock, using the original deadline. Bind retries
// to this operation so each attempt rechecks selection and explicit stops.
func retryHandoff(ctx context.Context, c selectedprofile.Profile, local deviceclient.LocalContextInfo, busy error) (sdk.Runtime, error) {
	state, err := activation.Read()
	if err != nil {
		return nil, errors.Join(busy, err)
	}
	change := state.ForRoot(local.DelegateRoot)
	if !change.Restarting() || (c.HandoffOperation != "" && c.HandoffOperation != change.Operation) {
		return nil, busy
	}
	c.HandoffOperation = change.Operation
	for {
		held, checkErr := connectorlease.Held(ctx, c.Directory)
		if held || checkErr != nil {
			return nil, errors.Join(busy, checkErr)
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(busy, ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
		runtime, openErr := acquireRuntime(ctx, c, local)
		if runtime != nil || !deviceclient.IsBusy(openErr) {
			return runtime, openErr
		}
		busy = openErr
	}
}

func acquireRuntime(startup context.Context, c selectedprofile.Profile, local deviceclient.LocalContextInfo) (sdk.Runtime, error) {
	var runtime sdk.Runtime
	err := profilelock.WithProfileLock(startup, c.Directory, func() error {
		if checkErr := selectedprofile.CheckStart(local.DelegateRoot); checkErr != nil {
			return checkErr
		}
		confirmed, checkErr := c.Inspect(startup)
		if checkErr != nil {
			return checkErr
		}
		if confirmed.InstallationSelection() != local.InstallationSelection() {
			return deviceclient.ErrConflict
		}
		runtime, checkErr = openConnector(startup, c, local.DelegateRoot)
		return checkErr
	})
	return runtime, err
}

// Open and publish under the profile startup lock. Serve owns the returned
// runtime even when a late stop or a failed claim prevents starting it.
func openConnector(ctx context.Context, c selectedprofile.Profile, root string) (sdk.Runtime, error) {
	if c.HandoffOperation != "" {
		if err := foregroundstop.CheckLogin(root, c.Directory, c.HandoffOperation); err != nil {
			return nil, err
		}
	}
	runtime, err := c.Client.OpenRuntime(ctx, c.Directory)
	if err != nil {
		return runtime, err
	}
	if c.HandoffOperation != "" {
		if err = foregroundstop.CheckStop(root, c.Directory, c.HandoffOperation); err != nil {
			return runtime, err
		}
	}
	runtime, err = connectorlease.Claim(ctx, c.Directory, runtime)
	if err != nil || c.HandoffOperation != "" {
		return runtime, err
	}
	return runtime, foregroundstop.Started(root, c.Directory)
}
