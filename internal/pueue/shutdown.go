package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlwire"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"golang.org/x/sys/unix"
)

// Only withPrivateLockContext constructs this borrowed native capability after
// acquiring the actual root bootstrap EX. The context is not a persisted grant.
type privateBootstrapEX struct {
	admission                sync.Mutex
	active                   bool
	root                     string
	lock                     *bootstrapLock
	identity                 controlwire.LeaseIdentity
	runtimeShutdownAttempted bool // One runtime shutdown attempt per acquired EX.
}

type (
	privateBootstrapEXKey struct{}
	privateShutdownKey    struct{}
)

type privateShutdownScope struct {
	bootstrap  *privateBootstrapEX
	configPath string
}

func withAcquiredPrivateBootstrapEX(ctx context.Context, root, name string, mode int, lock *bootstrapLock) (context.Context, error) {
	if name != "bootstrap.lock" || mode&unix.LOCK_EX == 0 {
		return ctx, nil
	}
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.closed || lock.file == nil {
		return nil, os.ErrClosed
	}
	identity, err := checkedBootstrapIdentity(root, lock.file)
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, privateBootstrapEXKey{}, &privateBootstrapEX{active: true, root: root, lock: lock, identity: identity}), nil
}

// consume linearizes new shutdown admission with callback revocation. admit
// may only inspect/update private admission state: no I/O, canonical calls or
// reentrant scope locking. Native prechecks must finish before this call.
func (bootstrap *privateBootstrapEX) consume(admit func() error) error {
	if bootstrap == nil {
		return fmt.Errorf("%w: private shutdown has no bootstrap scope", protocol.ErrBinding)
	}
	bootstrap.admission.Lock()
	defer bootstrap.admission.Unlock()
	if !bootstrap.active {
		return fmt.Errorf("%w: private shutdown bootstrap scope has ended", protocol.ErrBinding)
	}
	if admit != nil {
		return admit()
	}
	return nil
}

func revokeAcquiredPrivateBootstrapEX(ctx context.Context, lock *bootstrapLock) {
	bootstrap, tagged := ctx.Value(privateBootstrapEXKey{}).(*privateBootstrapEX)
	if !tagged || bootstrap == nil || bootstrap.lock != lock {
		return // A nested SH/other lock never revokes its inherited outer EX.
	}
	bootstrap.admission.Lock()
	bootstrap.active = false
	bootstrap.admission.Unlock()
}

// Nil is reserved for the existing unscoped legacy paths. Every qualified
// managed shutdown gets a final consume at the canonical owner.Start boundary.
// A future strict capture must establish its scope before using this helper.
func privateShutdownConsume(ctx context.Context, admit func() error) func() error {
	scope, scoped := ctx.Value(privateShutdownKey{}).(*privateShutdownScope)
	if !scoped || scope == nil {
		return nil
	}
	return func() error { return scope.bootstrap.consume(admit) }
}

func checkedBootstrapIdentity(root string, file *os.File) (controlwire.LeaseIdentity, error) {
	var stat, named unix.Stat_t
	path := filepath.Join(root, privatepath.SupervisorDirectory, "bootstrap.lock")
	if err := privatepath.RejectSymlinks(path); err != nil {
		return controlwire.LeaseIdentity{}, err
	}
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return controlwire.LeaseIdentity{}, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o077 != 0 {
		return controlwire.LeaseIdentity{}, fmt.Errorf("%w: bootstrap descriptor is not a protected regular file", protocol.ErrBinding)
	}
	if err := unix.Lstat(path, &named); err != nil {
		return controlwire.LeaseIdentity{}, err
	}
	identity := controlwire.LeaseIdentity{Device: uint64(stat.Dev), Inode: stat.Ino}
	if named.Mode&unix.S_IFMT != unix.S_IFREG || identity != (controlwire.LeaseIdentity{Device: uint64(named.Dev), Inode: named.Ino}) {
		return controlwire.LeaseIdentity{}, fmt.Errorf("%w: bootstrap descriptor no longer names the root lock", protocol.ErrBinding)
	}
	return identity, nil
}

// The canonical constructor owns this immutable fact. Dispatch never infers
// it from a runtime pathname, prefix, logical binding or containment check.
type privateClientConstruction struct {
	root          string
	runtimeConfig supervisorref.SupervisorRef
}

// Binding remains read-only-compatible. The actual shutdown consumer reports
// an optional qualification fault instead of silently bypassing its boundary.
func qualifyPrivateClientConstruction(client *Client) {
	if root, private := supervisorroot.ForConfig(client.runtimeBinding.ConfigPath); private {
		client.privateConstructionErr = recordPrivateClientConstruction(client, root)
	}
}

func recordPrivateClientConstruction(client *Client, root string) error {
	if client == nil || client.privateConstruction != nil {
		return protocol.ErrConfiguration
	}
	if client.privateConstructionErr != nil {
		return client.privateConstructionErr
	}
	resolution, err := client.resolution()
	if err != nil {
		return err
	}
	if _, err = configrecord.Read(client.runtimeBinding.ConfigPath, filepath.Join(root, privatepath.SupervisorDirectory), resolution); err != nil {
		return err
	}
	client.privateConstruction = &privateClientConstruction{root: root, runtimeConfig: client.runtimeBinding}
	return nil
}

// bindRecordedPredecessorTransport derives protocol transport without changing
// the logical predecessor or requiring it to be ready. Callers own the client
// until every pending command has settled.
func bindRecordedPredecessorTransport(ctx context.Context, root string, binding supervisorref.SupervisorRef, options Options) (*Client, error) {
	options, err := optionsForSavedBinding(binding, options)
	if err != nil {
		return nil, err
	}
	selected, err := recoveryselection.Client(binding, options.RuntimeClientExecutable)
	if err != nil {
		return nil, err
	}
	options.RuntimeClientExecutable = selected
	alias, found, err := recoveryconfig.ReadAlias(root)
	if err != nil {
		return nil, err
	}
	var client *Client
	if found {
		if !alias.Matches(binding) {
			return nil, fmt.Errorf("%w: recovery alias differs from recorded predecessor", protocol.ErrBinding)
		}
		daemon, daemonErr := recoveryselection.Daemon(binding, filepath.Join(filepath.Dir(selected), "pueued"))
		if daemonErr != nil {
			return nil, daemonErr
		}
		client, err = bindPrivateRecoveryTransport(ctx, alias.Record, binding, selected, daemon, options)
	} else {
		client, err = NewClient(binding, options)
	}
	if err != nil {
		return nil, err
	}
	resolution, err := client.resolution()
	if err == nil {
		var resolved configpath.Resolved
		resolved, err = configrecord.Read(client.runtimeBinding.ConfigPath, filepath.Join(root, privatepath.SupervisorDirectory), resolution)
		if err == nil {
			err = migrationconfig.Validate(resolved, filepath.Join(root, privatepath.SupervisorDirectory), binding.Endpoint)
		}
	}
	if err == nil {
		err = recordPrivateClientConstruction(client, root)
	}
	if err != nil {
		return nil, errors.Join(err, client.CloseAfterPending(err))
	}
	return client, nil
}

func (c *Client) privateShutdownContext(ctx context.Context) (context.Context, error) {
	// Legacy embedders retain their existing behavior, without a C3 claim. The
	// future Stop/retry boundary requires the managed external owner explicitly.
	if c.options.ControlOwnerExecutable == "" {
		return ctx, nil
	}
	if c.privateConstructionErr != nil {
		return nil, prooferr.Classify(fmt.Errorf("%w: private shutdown construction qualification failed", protocol.ErrBinding), c.privateConstructionErr)
	}
	bootstrap, tagged := ctx.Value(privateBootstrapEXKey{}).(*privateBootstrapEX)
	construction := c.privateConstruction
	if construction == nil {
		if tagged {
			return nil, fmt.Errorf("%w: private shutdown lacks canonical construction provenance", protocol.ErrBinding)
		}
		return ctx, nil
	}
	if !tagged || bootstrap == nil || bootstrap.root != construction.root {
		return nil, fmt.Errorf("%w: managed private shutdown requires the actual root bootstrap EX", protocol.ErrBinding)
	}
	if err := bootstrap.consume(nil); err != nil {
		return nil, err
	}
	if !supervisorref.SameSupervisorIdentity(c.runtimeBinding, construction.runtimeConfig) {
		return nil, fmt.Errorf("%w: private shutdown runtime configuration differs from its construction", protocol.ErrBinding)
	}
	return context.WithValue(ctx, privateShutdownKey{}, &privateShutdownScope{bootstrap: bootstrap, configPath: c.runtimeBinding.ConfigPath}), nil
}

func privateShutdownForwarding(ctx context.Context, files []*os.File) (*controlwire.Shutdown, error) {
	scope, ok := ctx.Value(privateShutdownKey{}).(*privateShutdownScope)
	if !ok || scope == nil {
		return nil, nil
	}
	if err := scope.bootstrap.consume(nil); err != nil {
		return nil, err
	}
	selected := -1
	for index, lock := range controlLeaseContextFrom(ctx).locks {
		if lock == scope.bootstrap.lock {
			selected = index
			break
		}
	}
	if selected < 0 || selected >= len(files) {
		return nil, fmt.Errorf("%w: shutdown bootstrap lease is not retained", protocol.ErrBinding)
	}
	identity, err := checkedBootstrapIdentity(scope.bootstrap.root, files[selected])
	if err != nil {
		return nil, err
	}
	if identity != scope.bootstrap.identity {
		return nil, fmt.Errorf("%w: shutdown bootstrap identity changed", protocol.ErrBinding)
	}
	return &controlwire.Shutdown{Root: scope.bootstrap.root, ConfigPath: scope.configPath, Bootstrap: identity, LeaseIndex: selected}, nil
}

func controlOwnerShutdownFiles(request controlwire.Request, leases []*os.File) ([]*os.File, error) {
	if request.Shutdown == nil {
		return nil, nil
	}
	shutdown := request.Shutdown
	if shutdown.LeaseIndex < 0 || shutdown.LeaseIndex >= len(leases) {
		return nil, protocol.ErrConfiguration
	}
	identity, err := checkedBootstrapIdentity(shutdown.Root, leases[shutdown.LeaseIndex])
	if err != nil {
		return nil, err
	}
	if identity != shutdown.Bootstrap {
		return nil, fmt.Errorf("%w: inherited shutdown bootstrap identity changed", protocol.ErrBinding)
	}
	return []*os.File{leases[shutdown.LeaseIndex]}, nil
}

func markControlLeaseCloseOnExec(file *os.File) error {
	flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFD, 0)
	if err != nil {
		return err
	}
	if _, err = unix.FcntlInt(file.Fd(), unix.F_SETFD, flags|unix.FD_CLOEXEC); err != nil {
		return err
	}
	observed, err := unix.FcntlInt(file.Fd(), unix.F_GETFD, 0)
	if err != nil {
		return err
	}
	if observed&unix.FD_CLOEXEC == 0 {
		return fmt.Errorf("%w: inherited control lease CLOEXEC not established", protocol.ErrBinding)
	}
	return nil
}
