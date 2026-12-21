package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// BindPrivate creates or reuses a supervisor owned by one Delegation Layer
// state root. The daemon is started only when the private endpoint is not
// ready; the caller never owns provider process lifetime.
func BindPrivate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (client *Client, resultErr error) {
	return bindPrivate(ctx, clientExecutable, daemonExecutable, stateRoot, options, nil)
}

// PreparePrivate binds the current private supervisor without starting its
// daemon. Callers must hold WithBootstrapLock before they later call
// StartPrivate; this split lets migration inspect a saved supervisor before a
// replacement can touch the shared queue.
func PreparePrivate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (client *Client, resultErr error) {
	bootstrapContext, cancel, options, err := privateBootstrapOptions(ctx, options)
	if err != nil {
		return nil, err
	}
	defer cancel()
	options, resolution, clientPath, daemonPath, base, lock, err := preparePrivateBootstrap(bootstrapContext, clientExecutable, daemonExecutable, stateRoot, options)
	if err != nil {
		return nil, err
	}
	defer finishPrivateBootstrap(&lock, &resultErr)
	return preparePrivateClient(bootstrapContext, stateRoot, options, resolution, clientPath, daemonPath, base, false, true)
}

func preparePrivateClient(ctx context.Context, stateRoot string, options Options, resolution pathcontext.Context, clientPath, daemonPath, base string, migrationOnly, cleanupSuccessful bool) (*Client, error) {
	configPath, _, err := privateBindingConfig(ctx, stateRoot, base, resolution, nil, options)
	if err != nil {
		return nil, err
	}
	if err = verifyExpectedPrivateBinding(ctx, clientPath, daemonPath, configPath, options, nil); err != nil {
		return nil, err
	}
	var client *Client
	var observation PrivateEndpointObservation
	if migrationOnly {
		client, err = Bind(ctx, clientPath, configPath, options)
		if err == nil {
			err = attachPrivateDaemon(client, daemonPath)
		}
	} else {
		// A refused endpoint does not preblock a prepared candidate. Its later
		// StartPrivate applies binding checks, then the canonical closure.
		client, observation, err = bindPrivateTransitionClient(ctx, clientPath, daemonPath, configPath, options, cleanupSuccessful)
	}
	if err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	if err = verifyExpectedPrivateBinding(ctx, clientPath, daemonPath, configPath, options, nil); err != nil {
		return nil, failPrivateTransitionClient(client, observation, err)
	}
	return client, nil
}

func bindPrivate(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, expected *supervisorref.SupervisorRef) (client *Client, resultErr error) {
	bootstrapContext, cancel, options, err := privateBootstrapOptions(ctx, options)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return bindPrivateWithBootstrapLock(bootstrapContext, clientExecutable, daemonExecutable, stateRoot, options, expected)
}

func bindPrivateWithBootstrapLock(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, expected *supervisorref.SupervisorRef) (client *Client, resultErr error) {
	if err := WithBootstrapLockContext(ctx, stateRoot, func(lockedContext context.Context) error {
		client, resultErr = bindPrivateLocked(lockedContext, clientExecutable, daemonExecutable, stateRoot, options, expected)
		return resultErr
	}); err != nil {
		resultErr = err
	}
	return client, resultErr
}

func bindPrivateLocked(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options, expected *supervisorref.SupervisorRef) (*Client, error) {
	resolution, err := privateResolution(options)
	if err != nil {
		return nil, err
	}
	clientPath, err := installedpath.Canonical(clientExecutable)
	if err != nil {
		return nil, err
	}
	daemonPath, err := installedpath.Canonical(daemonExecutable)
	if err != nil {
		return nil, err
	}
	return bindPrivateResolved(ctx, clientPath, daemonPath, stateRoot, resolution, options, expected)
}

func bindPrivateResolved(ctx context.Context, clientPath, daemonPath, stateRoot string, resolution pathcontext.Context, options Options, expected *supervisorref.SupervisorRef) (_ *Client, resultErr error) {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		return nil, err
	}
	if _, err := recoverPrivateIdentityPublication(stateRoot); err != nil {
		return nil, err
	}
	configPath, base, err := privateBindingConfig(ctx, stateRoot, base, resolution, expected, options)
	if err != nil {
		return nil, err
	}
	if err = verifyExpectedPrivateBinding(ctx, clientPath, daemonPath, configPath, options, expected); err != nil {
		return nil, err
	}
	client, observation, err := bindPrivateTransitionClient(ctx, clientPath, daemonPath, configPath, options, true)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = failPrivateTransitionClient(client, observation, resultErr)
		}
	}()
	ready := observation.ready()
	if err = verifyBoundPrivateSupervisor(ctx, client, stateRoot, expected, ready); err != nil {
		return nil, err
	}
	if ready {
		return client, nil
	}
	if err = verifyExpectedPrivateBinding(ctx, clientPath, daemonPath, configPath, options, expected); err != nil {
		return nil, err
	}
	if err = client.validatePrivateGenerationLaunch(stateRoot); err != nil {
		return nil, err
	}
	if err = client.closeRefusedPrivateEndpoint(ctx, observation); err != nil {
		return nil, err
	}
	if err = startDaemon(ctx, stateRoot, daemonPath, configPath, base, options); err != nil {
		return nil, err
	}
	if err = waitReady(ctx, client, options.ObservationTimeout); err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("private pueued did not become ready: %w", err))
	}
	if err = publishPrivateDaemonIdentityContext(ctx, base, client.Binding(), options.PrivateGenerationGuard); err != nil {
		return nil, err
	}
	return client, nil
}

// verifyBoundPrivateSupervisor applies BindPrivate's existing binding checks
// before a ready client is returned or a stopped daemon may be started.
func verifyBoundPrivateSupervisor(ctx context.Context, client *Client, stateRoot string, expected *supervisorref.SupervisorRef, ready bool) error {
	if err := matchExpectedPrivateBinding(client, expected); err != nil {
		return err
	}
	if err := restoreExpectedPrivateSupervisorBinding(ctx, stateRoot, expected, client.options.PrivateGenerationGuard); err != nil {
		return err
	}
	return bindingrecord.Verify(stateRoot, client.Binding(), ready)
}

func preparePrivateBootstrap(ctx context.Context, clientExecutable, daemonExecutable, stateRoot string, options Options) (normalized Options, resolution pathcontext.Context, clientPath, daemonPath, base string, lock *bootstrapLock, resultErr error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return Options{}, pathcontext.Context{}, "", "", "", nil, fmt.Errorf("%w: private supervisor root must be canonical and absolute", protocol.ErrConfiguration)
	}
	if err := refusePendingPrivateUpgrade(stateRoot); err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	normalized, err := normalizeOptions(options)
	if err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	resolution, err = privateResolution(normalized)
	if err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	clientPath, err = installedpath.Canonical(clientExecutable)
	if err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	daemonPath, err = installedpath.Canonical(daemonExecutable)
	if err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	base = filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err = provision.Base(base); err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	lock, err = acquireBootstrapLock(ctx, filepath.Join(base, "bootstrap.lock"))
	if err != nil {
		return Options{}, pathcontext.Context{}, "", "", "", nil, err
	}
	return normalized, resolution, clientPath, daemonPath, base, lock, nil
}

func privateBindingConfig(ctx context.Context, stateRoot, base string, resolution pathcontext.Context, expected *supervisorref.SupervisorRef, options Options) (configPath, privateBase string, resultErr error) {
	if expected == nil {
		return ensurePrivateConfigContext(ctx, stateRoot, resolution, options.PrivateGenerationGuard, options.PrivateTerminalEventRunner)
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, expected.ConfigPath) {
		return "", "", fmt.Errorf("%w: saved supervisor config is not private to the state root", protocol.ErrConfiguration)
	}
	// Recovery must fail closed when the saved config is absent or changed; it
	// must never recreate a default config before checking the saved binding,
	// because that could start a different queue.
	configPath = expected.ConfigPath
	if err := privatepath.RejectSymlinks(configPath); err != nil {
		return "", "", err
	}
	if _, err := os.Stat(configPath); err != nil {
		return "", "", prooferr.Classify(protocol.ErrBinding, fmt.Errorf("saved private supervisor config is unavailable: %w", err))
	}
	if err := provision.EnsureRuntime(configPath, base, resolution); err != nil {
		return "", "", err
	}
	return configPath, base, nil
}

func verifyExpectedPrivateBinding(ctx context.Context, clientPath, daemonPath, configPath string, options Options, expected *supervisorref.SupervisorRef) error {
	if expected == nil {
		return nil
	}
	bound, err := Bind(ctx, clientPath, configPath, options)
	if err != nil {
		return errors.Join(err, bound.CloseAfterPending(err))
	}
	if err := attachPrivateDaemon(bound, daemonPath); err != nil {
		return err
	}
	return matchExpectedPrivateBinding(bound, expected)
}

func matchExpectedPrivateBinding(client *Client, expected *supervisorref.SupervisorRef) error {
	if expected != nil && !supervisorref.SameSupervisorIdentity(client.Binding(), *expected) {
		return protocol.ErrBinding
	}
	return nil
}

func restoreExpectedPrivateSupervisorBinding(ctx context.Context, root string, expected *supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	if expected == nil {
		return nil
	}
	return restorePrivateSupervisorBindingFromSaved(ctx, root, *expected, guard)
}
