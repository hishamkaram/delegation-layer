package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/selfassumption"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

// endpointError keeps native classification available without rendering a
// caller-selected pathname, including the address embedded in net.OpError.
type endpointError struct {
	operation string
	pathBytes int
	cause     error
}

func (e *endpointError) Error() string {
	return fmt.Sprintf("infrastructure endpoint %s failed (path bytes=%d)", e.operation, e.pathBytes)
}
func (e *endpointError) Unwrap() error { return e.cause }

// ownedEndpoint owns the listener and identity-bound socket cleanup. Its Store
// is borrowed and must outlive cleanup. The caller keeps the protected parent
// stable through supported root lifecycle operations. Path identity checks do
// not make chmod/unlink atomic against malicious same-UID replacement.
// This resource is neither an RPC server nor daemon-start authority.
type ownedEndpoint struct {
	mu               sync.Mutex
	listener         *net.UnixListener
	store            rootidentity.Observer
	pin              taskdir.RootPin
	identity         infrastartup.EndpointIdentity
	listenerClosed   bool
	listenerCloseErr error
	removed          bool
}

func (e *ownedEndpoint) Identity() infrastartup.EndpointIdentity { return e.identity }

// listenEndpoint binds only an initially absent sequence endpoint. Any residue
// for that sequence is refused. Prior sequence paths are inert and preserved;
// proving a valid successor belongs to the startup settlement owner.
// Any nonnil result transfers cleanup ownership, even when err is nonnil.
func (j *intentJournal) listenEndpoint(ctx context.Context, lease *Lease, reference infrastartup.StartupReference) (endpoint *ownedEndpoint, resultErr error) {
	if j == nil {
		return nil, &endpointError{operation: "listen", cause: os.ErrInvalid}
	}
	resultErr = j.withOpen(ctx, func() error {
		if lease == nil || lease.identity.Path() != filepath.Join(j.pin.Root(), instancefile.Name) {
			return infraorigin.ErrIdentity
		}
		return lease.WithHeld(ctx, func() error {
			intent, err := j.validateEndpointAssumption(ctx, reference)
			if err != nil {
				return err
			}
			endpoint, err = bindInitialEndpoint(ctx, j.store, j.pin, intent)
			return err
		})
	})
	if resultErr != nil {
		return endpoint, &endpointError{operation: "listen", pathBytes: len(infrastartup.OwnerEndpointPath(j.pin.Root(), reference.Sequence)), cause: resultErr}
	}
	return endpoint, nil
}

// Called within the caller's one journal/lease guard; this validates evidence,
// and creates no authority token or recursive resource borrow.
func (j *intentJournal) validateEndpointAssumption(ctx context.Context, reference infrastartup.StartupReference) (infrastartup.StartupIntent, error) {
	if err := j.checkRoot(ctx); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	// The caller binds the endpoint on this answer, so the records are proven.
	return recordsValue(ctx, j, func(tx *taskdir.ControlTransaction, reader transactionread.Reader) (infrastartup.StartupIntent, error) {
		intent, err := startupread.ReferencedIntent(ctx, reader, j.pin, reference)
		if err != nil {
			return infrastartup.StartupIntent{}, err
		}
		if err = rootidentity.ValidateCurrentIntent(intent, j.pin, j.bootID); err != nil {
			return infrastartup.StartupIntent{}, err
		}
		assumption, err := startupread.Assumption(ctx, reader, j.pin, reference)
		if err != nil {
			return infrastartup.StartupIntent{}, err
		}
		if err = selfassumption.Validate(assumption, nativeproof.Borrow(tx).ProcessPresent); err != nil {
			return infrastartup.StartupIntent{}, err
		}
		return intent, nil
	})
}

// This budget bounds resource cleanup, never renews a startup/task deadline.
const endpointCleanupTimeout = 5 * time.Second

func bindInitialEndpoint(ctx context.Context, store rootidentity.Observer, pin taskdir.RootPin, intent infrastartup.StartupIntent) (*ownedEndpoint, error) {
	path := infrastartup.OwnerEndpointPath(pin.Root(), intent.Sequence)
	var existing unix.Stat_t
	if err := unix.Lstat(path, &existing); err == nil {
		return nil, fmt.Errorf("%w: initial endpoint is occupied", os.ErrExist)
	} else if !task.RecordAbsent(err) {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	endpoint := &ownedEndpoint{listener: listener, store: store, pin: pin, identity: infrastartup.EndpointIdentity{Path: path, DirectoryDev: pin.Device(), DirectoryInode: pin.Inode()}}
	socket, err := sockets.Observe(path)
	if err != nil {
		return finalizeFailedEndpointBirth(ctx, endpoint, err)
	}
	endpoint.identity.SocketDev, endpoint.identity.SocketInode = uint64(socket.Dev), uint64(socket.Ino)
	if err = endpoint.protectSocket(ctx); err != nil {
		return finalizeFailedEndpointBirth(ctx, endpoint, err)
	}
	return endpoint, nil
}

func finalizeFailedEndpointBirth(ctx context.Context, endpoint *ownedEndpoint, birthErr error) (*ownedEndpoint, error) {
	cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), endpointCleanupTimeout)
	defer cancelCleanup()
	cleanupErr := endpoint.closeContext(cleanupCtx)
	if cleanupErr != nil {
		return endpoint, errors.Join(birthErr, cleanupErr)
	}
	return nil, birthErr
}

func (e *ownedEndpoint) checkRoot(ctx context.Context) error {
	pin, err := e.store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(e.pin) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func (e *ownedEndpoint) protectSocket(ctx context.Context) error {
	if err := e.checkRoot(ctx); err != nil {
		return err
	}
	socket, err := sockets.Observe(e.identity.Path)
	if err != nil {
		return err
	}
	if !sockets.SameInode(socket, e.identity) {
		return infraorigin.ErrIdentity
	}
	// Portable native socket APIs expose no descriptor for chmod of the bound
	// filesystem inode. Check its identity immediately before and after chmod;
	// the protected-parent lifecycle assumption above remains required.
	if uint32(socket.Mode)&0o7777 != 0o600 {
		if err = os.Chmod(e.identity.Path, 0o600); err != nil {
			return err
		}
	}
	socket, err = sockets.Observe(e.identity.Path)
	if err != nil {
		return err
	}
	if err = sockets.Match(socket, e.identity); err != nil {
		return err
	}
	return errors.Join(e.checkRoot(ctx), ctx.Err())
}

// Close always closes the listener first. Socket cleanup succeeds only after
// current root and socket identity checks. On refusal it retains those facts
// for a bounded retry after the original root/path is restored; it never
// removes a replacement. Mode controls protection, not ownership; cleanup uses
// root/socket native identity, socket type and current UID. Listener closure
// alone is not cleanup success.
func (e *ownedEndpoint) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), endpointCleanupTimeout)
	defer cancel()
	return e.closeContext(ctx)
}

func (e *ownedEndpoint) closeContext(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.listenerClosed {
		e.listenerCloseErr = e.listener.Close()
		e.listenerClosed = true
	}
	if e.removed {
		return e.closeError(e.listenerCloseErr)
	}
	cleanupErr := e.removeSocket(ctx)
	if cleanupErr != nil {
		return e.closeError(errors.Join(e.listenerCloseErr, cleanupErr))
	}
	e.removed = true
	return e.closeError(e.listenerCloseErr)
}

func (e *ownedEndpoint) removeSocket(ctx context.Context) error {
	if err := e.checkRoot(ctx); err != nil {
		return err
	}
	socket, err := sockets.Observe(e.identity.Path)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !sockets.SameInode(socket, e.identity) {
		return infraorigin.ErrIdentity
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = unix.Unlink(e.identity.Path); err != nil {
		return err
	}
	if err = e.checkRoot(ctx); err != nil {
		return err
	}
	var visible unix.Stat_t
	if err = unix.Lstat(e.identity.Path, &visible); !task.RecordAbsent(err) {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}

func (e *ownedEndpoint) closeError(err error) error {
	if err == nil {
		return nil
	}
	return &endpointError{operation: "close", pathBytes: len(e.identity.Path), cause: err}
}
