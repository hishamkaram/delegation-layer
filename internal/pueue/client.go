// Package pueue owns supervisor clients, their leases and private runtime recovery.
package pueue

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Pending and its results expose observation only. The internal transport owns
// command startup, completion and access to the process wait.
type (
	CommandResult = transport.CommandResult
	Pending       = transport.Pending
	InFlightError = transport.InFlightError
)

// Client keeps immutable supervisor identity and owns only the bounded
// background maintenance it admits. Observations synchronize through their
// own command completion handles.
type Client struct {
	// binding is the durable supervisor reference used by task records and
	// permits. runtimeBinding is the executable pair currently used to reach it.
	binding             supervisorref.SupervisorRef
	runtimeBinding      supervisorref.SupervisorRef
	options             Options
	cleanup             func() error
	workOwner           *clientWorkOwner
	ownsWorkOwner       bool
	privateConstruction *privateClientConstruction
	// Bind owns this immutable optional-qualification cause. Observations do
	// not change it; managed shutdown surfaces it instead of gaining a fact.
	privateConstructionErr error
}

type clientWorkOwner struct {
	mu                     sync.Mutex
	closing                bool
	privateMaintenance     bool
	privateMaintenanceDone chan struct{}
	work                   sync.WaitGroup
}

// Bind validates an explicit config and executable before recording a binding.
func Bind(ctx context.Context, executable, configPath string, options Options) (*Client, error) {
	options, err := normalizeOptions(options)
	if err != nil {
		return nil, err
	}
	path, err := installedpath.Canonical(executable)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(configPath) || filepath.Clean(configPath) != configPath {
		return nil, protocol.ErrConfiguration
	}
	if legacyref.ClientPath(filepath.Dir(filepath.Dir(configPath)), path) {
		return nil, fmt.Errorf("%w: historical executable copy requires installed client selection", protocol.ErrBinding)
	}
	c := &Client{
		options:       options,
		binding:       supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: path, ConfigPath: configPath},
		workOwner:     &clientWorkOwner{},
		ownsWorkOwner: true,
	}
	c.runtimeBinding = c.binding
	current, err := c.readBinding()
	if err != nil {
		return nil, err
	}
	version, err := c.checkVersion(ctx)
	if err != nil {
		return c, err
	}
	current.ObservedVersion = version
	c.binding = current
	c.runtimeBinding = current
	qualifyPrivateClientConstruction(c)
	return c, nil
}

// BindSaved reopens a previously recorded supervisor for bounded, read-only
// reconciliation. Its saved path-resolution context is pinned before the
// executable is inspected, so migration does not silently bind a different
// user configuration. When inspection remains in flight, the returned client
// owns the pending command and must be closed with CloseAfterPending.
//
// The canonical saved reference remains unchanged. Selected installed clients
// prove compatibility through the bounded version/status protocol; recorded
// executable fingerprints are historical data and are never recalculated.
func BindSaved(ctx context.Context, saved supervisorref.SupervisorRef, options Options) (*Client, error) {
	if err := supervisorref.ValidateFreshSupervisorRef(saved); err != nil {
		return nil, err
	}
	resolved, err := optionsForSavedBinding(saved, options)
	if err != nil {
		return nil, err
	}
	selected, err := recoveryselection.Client(saved, options.RuntimeClientExecutable)
	if err != nil {
		return nil, err
	}
	client, err := Bind(ctx, selected, saved.ConfigPath, resolved)
	if err != nil {
		return client, err
	}
	if !supervisorref.SameSupervisorIdentity(client.Binding(), saved) {
		return client, protocol.ErrBinding
	}
	if _, private := supervisorroot.ForConfig(saved.ConfigPath); private && saved.DaemonExecutable != "" {
		daemon, daemonErr := recoveryselection.Daemon(saved, filepath.Join(filepath.Dir(selected), "pueued"))
		if daemonErr != nil {
			return client, daemonErr
		}
		if err = attachPrivateDaemon(client, daemon); err != nil {
			return client, err
		}
	}
	client.binding = saved
	return client, nil
}

// BindSavedForMigrationWithClient is the migration form of BindSaved with an
// explicit verified client executable. It is used when an upgrade removed the
// executable recorded in the legacy binding while the legacy endpoint remains
// reachable.
func BindSavedForMigrationWithClient(ctx context.Context, saved supervisorref.SupervisorRef, clientExecutable string, options Options) (*Client, error) {
	if err := generationref.ValidateSaved(saved); err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	resolved, err := optionsForSavedBinding(saved, options)
	if err != nil {
		return nil, err
	}
	if clientExecutable == "" {
		clientExecutable = options.RuntimeClientExecutable
	}
	selected, err := recoveryselection.Client(saved, clientExecutable)
	if err != nil {
		return nil, err
	}
	return bindSavedForMigrationWithClient(ctx, saved, selected, resolved)
}

func bindSavedForMigrationWithClient(ctx context.Context, saved supervisorref.SupervisorRef, clientExecutable string, options Options) (*Client, error) {
	client, err := Bind(ctx, clientExecutable, saved.ConfigPath, options)
	if err != nil {
		return client, err
	}
	migration, migrationErr := bindSavedMigrationClient(ctx, saved, client)
	if migration == nil && migrationErr != nil {
		// Bind succeeded, so this client remains the stable owner for every
		// later validation failure. Endpoint-migration staging owns its own
		// temporary config cleanup and retains any pending command in the error.
		return client, migrationErr
	}
	return migration, migrationErr
}

// NewClient constructs from saved identity without consulting external files.
// Each operation performs its own fresh validation before execution.
func NewClient(saved supervisorref.SupervisorRef, options Options) (*Client, error) {
	if err := supervisorref.ValidateFreshSupervisorRef(saved); err != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	if err := installedpath.ValidateRuntimeClient(saved, options.RuntimeClientExecutable); err != nil {
		return nil, err
	}
	options, err := normalizeOptions(options)
	if err != nil {
		return nil, err
	}
	if resolution, present, resolutionErr := pathcontext.FromBinding(saved); resolutionErr != nil {
		return nil, prooferr.Classify(protocol.ErrBinding, resolutionErr)
	} else if present {
		if options.Resolution != nil && !pathcontext.Same(*options.Resolution, resolution) {
			return nil, protocol.ErrConfiguration
		}
		options.Resolution = &resolution
		options.resolutionPinned = true
		if options.Environment == nil || len(options.Environment) > 0 {
			options.Environment = controlenv.ForResolution(options.Environment, resolution)
		}
	}
	return &Client{
		binding: saved, runtimeBinding: installedpath.RuntimeBinding(saved, options.RuntimeClientExecutable), options: options,
		workOwner: &clientWorkOwner{}, ownsWorkOwner: true,
	}, nil
}

func normalizeOptions(options Options) (Options, error) {
	if options.ObservationTimeout == 0 {
		options.ObservationTimeout = DefaultObservationTimeout
	}
	if options.ObservationTimeout < 0 {
		return Options{}, protocol.ErrConfiguration
	}
	if options.Resolution != nil {
		copy := *options.Resolution
		options.Resolution = &copy
	}
	if options.Environment != nil {
		options.Environment = append([]string{}, options.Environment...)
	}
	if options.PrivateMaintenanceEnvironment != nil {
		options.PrivateMaintenanceEnvironment = append([]string{}, options.PrivateMaintenanceEnvironment...)
	}
	return options, nil
}

func (c *Client) Binding() supervisorref.SupervisorRef { return c.binding }

// ControlTimeout projects the canonical finite control budget of this client.
func (c *Client) ControlTimeout() time.Duration {
	if c == nil {
		return 0
	}
	return PrivateControlTimeout(c.options)
}

// RuntimeBinding returns the verified executable/configuration generation
// currently used for control commands. It can differ from Binding during a
// saved-task recovery, where the durable task reference remains unchanged.
func (c *Client) RuntimeBinding() supervisorref.SupervisorRef { return c.runtimeBinding }

// Close waits for admitted background maintenance, then removes any short-lived
// migration configuration owned by this client.
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.closeBackgroundWork()
	if c.cleanup == nil {
		return nil
	}
	cleanup := c.cleanup
	c.cleanup = nil
	return cleanup()
}

// CloseAfterPending closes synchronously when no command is pending. When err
// retains unfinished command ownership, it prevents new work and transfers
// final cleanup to that existing work owner so the finite caller can return.
// A timed-out command owns its process through Pending; removing a short-lived
// migration config before that ownership ends can change the supervisor it
// observes.
func (c *Client) CloseAfterPending(err error) error {
	if c == nil {
		return nil
	}
	if c.options.WaitForPendingClose {
		if c.options.pendingCloseObserver != nil && len(transport.PendingHandles(err)) > 0 {
			c.options.pendingCloseObserver()
		}
		return c.Close()
	}
	c.beginBackgroundClose()
	cleanup := c.takeCleanup()
	if len(transport.PendingHandles(err)) == 0 {
		c.waitBackgroundWork()
		if cleanup == nil {
			return nil
		}
		return cleanup()
	}
	if cleanup == nil {
		return nil
	}
	owner := c.workOwner
	owned := c.ownsWorkOwner
	go func() {
		if owned && owner != nil {
			owner.work.Wait()
		}
		if cleanupErr := cleanup(); cleanupErr != nil {
			c.ReportDiagnostic(fmt.Errorf("delegation-layer: deferred private supervisor cleanup failed: %w", cleanupErr))
		}
	}()
	return nil
}

// WithObservationTimeout returns an independent client with the same bound
// supervisor identity and a different finite command observation timeout. The
// binding and runtime executable pair remain unchanged; this is used when a
// bounded inspection needs a longer observation window without changing the
// timeout for ordinary supervisor controls.
func (c *Client) WithObservationTimeout(timeout time.Duration) (*Client, error) {
	if c == nil {
		return nil, protocol.ErrConfiguration
	}
	options := c.options
	options.ObservationTimeout = timeout
	return c.withCommandOptions(options)
}

// WithCommandEnvironment derives one command client without changing daemon
// startup options, supervisor identity, or ownership of pending commands.
func (c *Client) WithCommandEnvironment(environment []string) (*Client, error) {
	if c == nil {
		return nil, protocol.ErrConfiguration
	}
	options := c.options
	options.Environment = environment
	return c.withCommandOptions(options)
}

func (c *Client) withCommandOptions(options Options) (*Client, error) {
	options, err := normalizeOptions(options)
	if err != nil {
		return nil, err
	}
	return &Client{
		binding: c.binding, runtimeBinding: c.runtimeBinding, options: options,
		workOwner:              c.workOwner,
		privateConstruction:    c.privateConstruction,
		privateConstructionErr: c.privateConstructionErr,
	}, nil
}

func (c *Client) closeBackgroundWork() {
	c.beginBackgroundClose()
	c.waitBackgroundWork()
}

func (c *Client) beginBackgroundClose() {
	if c == nil || !c.ownsWorkOwner || c.workOwner == nil {
		return
	}
	c.workOwner.mu.Lock()
	c.workOwner.closing = true
	c.workOwner.mu.Unlock()
}

func (c *Client) waitBackgroundWork() {
	if c == nil || !c.ownsWorkOwner || c.workOwner == nil {
		return
	}
	c.workOwner.work.Wait()
}

func (c *Client) takeCleanup() func() error {
	if c == nil || c.cleanup == nil {
		return nil
	}
	cleanup := c.cleanup
	c.cleanup = nil
	return cleanup
}

// backgroundClient runs commands covered by an already-admitted outer work
// token. It must never be returned to a caller or closed independently.
func (c *Client) backgroundClient() *Client {
	if c == nil {
		return nil
	}
	worker := *c
	worker.cleanup = nil
	worker.workOwner = nil
	worker.ownsWorkOwner = false
	return &worker
}

func (c *Client) beginCommandWork() (func(), error) {
	if c == nil {
		return nil, protocol.ErrConfiguration
	}
	if c.workOwner == nil {
		return func() {}, nil
	}
	c.workOwner.mu.Lock()
	defer c.workOwner.mu.Unlock()
	if c.workOwner.closing {
		return nil, protocol.ErrConfiguration
	}
	c.workOwner.work.Add(1)
	return c.workOwner.work.Done, nil
}

func (c *Client) beginPrivateMaintenance() (finish func(), done <-chan struct{}, available bool) {
	if c == nil || c.workOwner == nil {
		return nil, nil, false
	}
	c.workOwner.mu.Lock()
	if c.workOwner.closing {
		c.workOwner.mu.Unlock()
		return nil, nil, false
	}
	if c.workOwner.privateMaintenance {
		done = c.workOwner.privateMaintenanceDone
		c.workOwner.mu.Unlock()
		return nil, done, true
	}
	doneChannel := make(chan struct{})
	c.workOwner.privateMaintenance = true
	c.workOwner.privateMaintenanceDone = doneChannel
	c.workOwner.work.Add(1)
	c.workOwner.mu.Unlock()
	return func() {
		c.workOwner.mu.Lock()
		c.workOwner.privateMaintenance = false
		c.workOwner.privateMaintenanceDone = nil
		close(doneChannel)
		c.workOwner.mu.Unlock()
		c.workOwner.work.Done()
	}, doneChannel, true
}

// Reconcile never adds work. Empty, duplicate, malformed and mismatched rows
// remain unknown, including when a reachable queue is empty.
func (c *Client) Reconcile(ctx context.Context, identity protocol.Identity) (queueobservation.Observation, error) {
	selection, err := c.selectLabel(ctx, identity)
	if err != nil {
		return selection.observation, err
	}
	return selection.observation, selection.err
}

// labelSelection is the verdict of one parsed exact-label query. rows is the
// verified number of returned rows carrying the label; err is ErrUnknown
// unless exactly one row matches the identity.
type labelSelection struct {
	observation queueobservation.Observation
	rows        int
	err         error
}

// selectLabel runs the exact-label status query and its canonical selector.
// The error reports a validation, binding, or query fault, in which case the
// selection is the unknown observation with any pending command.
func (c *Client) selectLabel(ctx context.Context, identity protocol.Identity) (labelSelection, error) {
	identity = queueobservation.Snapshot(identity)
	unknown := labelSelection{observation: queueobservation.Observation{State: protocol.StateUnknown, Identity: identity, Binding: c.binding}}
	if err := queueobservation.Validate(identity); err != nil {
		return unknown, err
	}
	if err := c.verify(ctx); err != nil {
		unknown.observation.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	snapshot, err := c.snapshotAfterVerify(ctx, "label="+identity.Label())
	if err != nil {
		unknown.observation.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	observation, rows, err := queueobservation.MatchLabelRows(snapshot.Jobs, identity, c.binding)
	return labelSelection{observation: observation, rows: rows, err: err}, nil
}
