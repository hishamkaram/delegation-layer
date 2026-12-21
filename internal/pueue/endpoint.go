package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/pidfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Shutdown requests graceful termination through the exact bound endpoint.
// It never falls back to a process signal or a different supervisor.
func (c *Client) Shutdown(ctx context.Context) error {
	_, err := c.ShutdownDispatched(ctx)
	return err
}

// ShutdownDispatched reports observed Start or retained command ownership.
// False is not proof that nothing ran: owner.Start may succeed while its
// started frame is lost. Callers must retain the error/command ownership and
// must not infer permission to retry from this boolean alone.
func (c *Client) ShutdownDispatched(ctx context.Context) (dispatched bool, resultErr error) {
	command, err := c.shutdownCommand(ctx, nil)
	if err != nil {
		if command.invoked {
			err = prooferr.Classify(protocol.ErrBinding, err)
		}
		return command.dispatched, err
	}
	if command.result.ExitCode != 0 {
		return command.dispatched, fmt.Errorf("%w: supervisor shutdown was rejected", protocol.ErrBinding)
	}
	return command.dispatched, nil
}

type privateShutdownCommand struct {
	result     CommandResult
	dispatched bool
	invoked    bool
}

// Both ordinary and runtime shutdown use this exact qualified command owner.
// The caller owns projection; this boundary preserves raw completion evidence.
func (c *Client) shutdownCommand(ctx context.Context, settlement *controlCommandSettlement) (privateShutdownCommand, error) {
	if c == nil {
		return privateShutdownCommand{}, protocol.ErrConfiguration
	}
	if err := c.verify(ctx); err != nil {
		return privateShutdownCommand{}, err
	}
	shutdownContext, scopeErr := c.privateShutdownContext(ctx)
	if scopeErr != nil {
		return privateShutdownCommand{}, scopeErr
	}
	command := privateShutdownCommand{invoked: true}
	result, err := c.commandWithSettlement(shutdownContext, privateShutdownConsume(shutdownContext, nil), settlement, "shutdown")
	if pending := transport.PendingFrom(err); pending != nil {
		command.dispatched = true
		result, err = transport.AwaitPending(ctx, pending)
	}
	command.result, command.dispatched = result, command.dispatched || result.Started
	return command, err
}

// ObservePrivateEndpoint observes the exact private endpoint without cleanup,
// closure, or start. Absent and refused are reported only for a clean
// completed command and the exact Unix observation; every other fault is the
// operational error.
func (c *Client) ObservePrivateEndpoint(ctx context.Context) (PrivateEndpointObservation, error) {
	if !isPrivateClient(c) {
		return PrivateEndpointObservation{}, protocol.ErrConfiguration
	}
	_, observation, err := privateClientObserveSnapshot(ctx, c, false)
	return observation, err
}

// Reachable performs a bounded, read-only readiness probe and reports whether
// the bound endpoint answered a valid status request. A normal endpoint
// absence is represented by (false, nil); malformed or changed bindings remain
// errors so callers cannot mistake incompatibility for a stopped daemon.
func (c *Client) Reachable(ctx context.Context) (bool, error) {
	return c.available(ctx)
}

// VerifyPrivateMigrationEndpoint checks the endpoint that an explicit
// migration would replace before any successor can be started. A stopped
// daemon with the same persisted launch identity is an ordinary restart, so it
// remains safe to start. A stopped daemon whose identity differs from the
// current launch pair is an upgrade migration; without a durable predecessor
// journal, migration must stop rather than risk running two daemons for one
// queue.
func (c *Client) VerifyPrivateMigrationEndpoint(ctx context.Context, stateRoot string) error {
	if c == nil || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return protocol.ErrConfiguration
	}
	// Migration verification is a lifecycle decision. It requires the full
	// status protocol so a malformed task response cannot be mistaken for a
	// recoverable private supervisor. Admission reuses a separately established
	// bounded group proof only for its already-live scheduling path.
	// A refusal is only unavailability here: the existing provenance checks
	// decide whether a later StartPrivate may enter the canonical closure.
	observation, err := c.availableForTransition(ctx, true)
	if err != nil {
		return err
	}
	if observation.ready() {
		return nil
	}
	refusal := observation.projectedError()
	_, identityPresent, err := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil {
		return errors.Join(err, refusal)
	}
	if identityPresent {
		_, bindingPresent, bindingErr := bindingrecord.Read(stateRoot)
		if bindingErr != nil {
			return errors.Join(bindingErr, refusal)
		}
		if bindingPresent {
			return nil
		}
		return prooferr.Classify(fmt.Errorf("%w: private supervisor endpoint is unreachable and its logical predecessor binding is unavailable", protocol.ErrPrivateSupervisorMigrationRequired), refusal)
	}
	bootstrapPending, bootstrapErr := bootstraprecord.LegacyPending(stateRoot)
	if bootstrapErr != nil {
		return errors.Join(bootstrapErr, refusal)
	}
	if bootstrapPending {
		return nil
	}
	return prooferr.Classify(fmt.Errorf("%w: private supervisor endpoint is unreachable and its predecessor identity is unavailable", protocol.ErrPrivateSupervisorMigrationRequired), refusal)
}

// WaitUnavailable waits until the exact endpoint no longer answers a valid
// status request and, when the private supervisor's PID is recorded, until
// that process has exited. It is used only after a successful Delegate-owned
// shutdown. Verification errors are returned immediately because they cannot
// prove that the endpoint has disappeared.
func (c *Client) WaitUnavailable(ctx context.Context) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if ctx == nil {
		return context.Canceled
	}
	pid, pidRecorded, err := c.privateDaemonPID()
	if err != nil {
		return err
	}
	process := processid.Identity{}
	processPresent := false
	if pidRecorded {
		process, processPresent, err = c.inspectProcessIdentity(pid)
		if err != nil {
			return err
		}
	}
	return c.waitUnavailable(ctx, process, pidRecorded, processPresent)
}

// WaitUnavailableWithPID waits for a previously captured private daemon PID
// as well as the exact endpoint. Migration captures the PID before sending
// shutdown, because a graceful daemon may remove its PID file before the
// caller starts waiting.
func (c *Client) WaitUnavailableWithPID(ctx context.Context, pid int) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if pid <= 0 {
		return fmt.Errorf("%w: private supervisor PID is invalid", protocol.ErrBinding)
	}
	process, present, err := c.inspectProcessIdentity(pid)
	if err != nil {
		return err
	}
	return c.waitUnavailable(ctx, process, true, present)
}

func (c *Client) waitUnavailableWithProcess(ctx context.Context, process processid.Identity) error {
	if process.PID <= 0 || process.StartToken == "" {
		return fmt.Errorf("%w: private supervisor process identity is incomplete", protocol.ErrBinding)
	}
	return c.waitUnavailable(ctx, process, true, true)
}

func (c *Client) waitUnavailable(ctx context.Context, process processid.Identity, pidRecorded, processPresent bool) error {
	if ctx == nil {
		return context.Canceled
	}
	path, err := endpointprobe.SocketPath(c.runtimeBinding.Endpoint)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		unavailable, err := c.privateEndpointUnavailable(ctx, path, process, pidRecorded, processPresent)
		if err != nil {
			return err
		}
		if unavailable {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c *Client) privateEndpointUnavailable(ctx context.Context, path string, process processid.Identity, pidRecorded, processPresent bool) (bool, error) {
	unavailable, refused, err := endpointprobe.Probe(ctx, path)
	if err != nil {
		return false, err
	}
	processUnavailable := true
	if processPresent {
		processUnavailable, err = c.privateProcessUnavailable(process)
		if err != nil {
			return false, err
		}
	}
	if refused && pidRecorded && processUnavailable {
		unavailable, err = c.removeStalePrivateEndpoint(ctx, path, process)
		if err != nil {
			return false, err
		}
	}
	return unavailable && processUnavailable, nil
}

// removeStalePrivateEndpoint removes only a state-rooted Unix socket whose
// recorded daemon is already gone. The socket must be in the private runtime
// directory or be the exact compact endpoint of the authenticated runtime
// config. Callers reach this through the bootstrap transition lock, so a
// Delegate-owned successor cannot race the ownership check and lose its live
// endpoint.
func (c *Client) removeStalePrivateEndpoint(ctx context.Context, path string, process processid.Identity) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !isPrivateClient(c) {
		return false, nil
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return false, nil
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := privatepath.Within(filepath.Join(base, "run"), path); err != nil {
		authorized, authorizeErr := c.privateCompactEndpointAuthorized(base, path)
		if authorizeErr != nil || !authorized {
			return false, prooferr.Classify(fmt.Errorf("%w: private supervisor socket is outside its runtime directory", protocol.ErrBinding), authorizeErr)
		}
	}
	if unavailable, err := c.privateProcessUnavailable(process); err != nil {
		return false, err
	} else if !unavailable {
		return false, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect stale private supervisor socket: %w", err))
	}
	if info.Mode()&os.ModeSocket == 0 {
		return false, fmt.Errorf("%w: private supervisor endpoint is not a Unix socket", protocol.ErrBinding)
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("remove stale private supervisor socket: %w", err))
	}
	return true, recordfile.SyncDirectory(base)
}

// privateCompactEndpointAuthorized reports whether path is the exact compact
// endpoint base/s selected by the authenticated runtime config: the bound
// config digest, resolved config digest, endpoint and recorded resolution must
// still match the current config. It needs no client executable, as the run
// layout does not. Any other path outside the run directory, a forged base/s
// for a config that selects another endpoint, or a config changed after
// binding stays unauthorized.
func (c *Client) privateCompactEndpointAuthorized(base, path string) (bool, error) {
	if path != managedconfig.CompactSocketPath(base) || c.runtimeBinding.Endpoint != "unix:"+path {
		return false, nil
	}
	return c.runtimeConfigAuthenticated()
}

func (c *Client) privateDaemonPID() (pid int, present bool, resultErr error) {
	if c == nil {
		return 0, false, protocol.ErrConfiguration
	}
	if !isPrivateClient(c) {
		return 0, false, nil
	}
	configData, err := recordfile.Read(c.runtimeBinding.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return 0, false, fmt.Errorf("%w: read private supervisor config for PID: %w", protocol.ErrConfiguration, err)
	}
	resolved, _, err := configrecord.Resolve(configData, c.resolution)
	if err != nil {
		return 0, false, err
	}
	stateRoot, _ := supervisorroot.ForConfig(c.binding.ConfigPath)
	if err = resolved.ValidateIsolation(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		return 0, false, err
	}
	return pidfile.Read(resolved.PIDPath)
}
