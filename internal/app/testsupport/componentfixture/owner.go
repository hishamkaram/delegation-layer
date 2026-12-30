package componentfixture

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type Lifetime uint8

const (
	Finite Lifetime = iota + 1
	Persistent
)

// CleanupTimeout only bounds cleanup that never finishes.
const CleanupTimeout = hanglimit.Duration

type guardCall struct{ kind string }

type DaemonWait struct {
	pid    int
	done   <-chan struct{}
	client *pueue.Client
}

type endpointOwner struct {
	listener net.Listener
	done     chan struct{}
}

// This owner supplies explicit ports only to fake-CLI component setup. It
// proves no native placement and is never installed in production Dependencies.
// The test joins its concurrent work before cleanup; this owner then refuses
// further callbacks and closes actual daemon waits before their borrowers.
type Owner struct {
	mu            sync.Mutex
	base          string
	root          string
	directory     *os.File
	lifetime      Lifetime
	closing       bool
	calls         []guardCall
	waits         []DaemonWait
	pending       []<-chan struct{}
	clients       []*pueue.Client
	store         *taskdir.Store
	rootDirectory *os.File
	tasks         []*taskdir.TaskDir
	endpoints     []*endpointOwner
	closeOnce     sync.Once
	closeErr      error
}

func New(t *testing.T, lifetime Lifetime) *Owner {
	t.Helper()
	return NewIn(t, lifetime, "")
}

func NewIn(t *testing.T, lifetime Lifetime, parent string) *Owner {
	t.Helper()
	owner := &Owner{lifetime: lifetime}
	t.Cleanup(func() { owner.Cleanup(t) })
	base, err := os.MkdirTemp(parent, "dl-sc-")
	owner.base = base
	if err != nil {
		t.Fatal(err)
	}
	absolute, err := filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatal(err)
	}
	owner.base = canonical
	owner.root = filepath.Join(owner.base, "state")
	owner.directory, err = os.Open(owner.base)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func (f *Owner) SetupOptions(options pueue.Options) pueue.Options {
	options.DaemonStartGuard = f
	options.PrivateGenerationGuard = f
	options.DaemonWaitOwner = f
	options.WaitForPendingClose = true
	return options
}

func (f *Owner) BindPrivate(ctx context.Context, clientPath, daemonPath string, options pueue.Options) (*pueue.Client, error) {
	before := len(f.DaemonWaits())
	client, err := pueue.BindPrivate(ctx, clientPath, daemonPath, f.root, f.SetupOptions(options))
	f.OwnClient(client, err)
	f.OwnDaemonClients(client, before)
	return client, err
}

func (f *Owner) OwnDaemonClients(client *pueue.Client, first int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for index := first; index < len(f.waits); index++ {
		f.waits[index].client = client
	}
}

func (f *Owner) GuardDaemonStart(ctx context.Context, root string, start func() error) error {
	return f.invoke(ctx, root, "start", start)
}

func (f *Owner) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	return f.invoke(ctx, root, "commit", commit)
}

func (f *Owner) invoke(ctx context.Context, root, kind string, callback func() error) error {
	if ctx == nil || callback == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.closing || f.root == "" || root != f.root {
		return pueue.ErrInfrastructureOwnerRequired
	}
	f.calls = append(f.calls, guardCall{kind: kind})
	return callback()
}

func (f *Owner) RegisterDaemonWait(root string, pid int, done <-chan struct{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if root != f.root || pid <= 0 || done == nil {
		return os.ErrInvalid
	}
	// Start already happened. Retain its actual sole-Wait completion even if
	// cleanup has begun; rejecting registration cannot unwind native Start.
	f.waits = append(f.waits, DaemonWait{pid: pid, done: done})
	return nil
}

func (f *Owner) OwnClient(client *pueue.Client, cause error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if client != nil && !slices.Contains(f.clients, client) {
		f.clients = append(f.clients, client)
	}
	var inFlight *pueue.InFlightError
	if errors.As(cause, &inFlight) && inFlight.Pending != nil {
		f.pending = append(f.pending, inFlight.Pending.Done())
	}
}

func (f *Owner) OwnStore(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if f.store == store && f.rootDirectory != nil {
		return
	}
	f.store = store
	if store == nil {
		return
	}
	// Older fixture creators transfer their Store from t.Cleanup, after the
	// test context ends. This finite pin capture owns cleanup, not admission.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), CleanupTimeout)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.rootDirectory, err = os.Open(pin.Root())
	if err != nil {
		t.Fatal(err)
	}
}

func (f *Owner) OwnTask(td *taskdir.TaskDir) {
	if td != nil && !slices.Contains(f.tasks, td) {
		f.tasks = append(f.tasks, td)
	}
}

func (f *Owner) Listen(t *testing.T, endpoint string) {
	t.Helper()
	path, unix := strings.CutPrefix(endpoint, "unix:")
	if !unix || !filepath.IsAbs(path) {
		t.Fatal("component supervisor requires an absolute Unix endpoint")
	}
	owned := &endpointOwner{}
	f.endpoints = append(f.endpoints, owned)
	var err error
	owned.listener, err = net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	owned.done = make(chan struct{})
	go func() {
		defer close(owned.done)
		for {
			connection, acceptErr := owned.listener.Accept()
			if acceptErr != nil {
				return
			}
			if closeErr := connection.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	}()
}

func (f *Owner) Cleanup(t *testing.T) {
	t.Helper()
	f.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), CleanupTimeout)
		defer cancel()
		f.closeErr = f.close(ctx)
	})
	if f.closeErr != nil {
		t.Errorf("retained component supervisor fixture %s: %v", f.base, f.closeErr)
	}
}

func (f *Owner) close(ctx context.Context) error {
	f.mu.Lock()
	f.closing = true
	waits := slices.Clone(f.waits)
	f.mu.Unlock()
	if f.base == "" {
		return nil
	}
	if err := f.checkPins(ctx); err != nil {
		return err
	}
	for _, done := range f.pending {
		select {
		case <-done:
		case <-ctx.Done():
			return fmt.Errorf("component control Wait unresolved: %w", ctx.Err())
		}
	}
	if err := f.StopDaemons(ctx, waits); err != nil {
		return err
	}
	if err := Await(ctx, waits); err != nil {
		return err
	}
	if err := f.closeBorrowers(); err != nil {
		return err
	}
	return f.remove()
}

func (f *Owner) DaemonWaits() []DaemonWait {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.waits)
}

func (f *Owner) StopDaemons(ctx context.Context, waits []DaemonWait) error {
	if f.lifetime != Persistent || Closed(waits) {
		return nil
	}
	return pueue.WithBootstrapLockContext(ctx, f.root, func(locked context.Context) error {
		for _, wait := range waits {
			if err := stopComponentDaemon(locked, wait); err != nil {
				return err
			}
		}
		return nil
	})
}

func Closed(waits []DaemonWait) bool {
	for _, wait := range waits {
		select {
		case <-wait.done:
		default:
			return false
		}
	}
	return true
}

func stopComponentDaemon(ctx context.Context, wait DaemonWait) error {
	select {
	case <-wait.done:
		return nil
	default:
	}
	if wait.client == nil {
		return fmt.Errorf("started component daemon %d has no shutdown client", wait.pid)
	}
	if err := wait.client.Shutdown(ctx); err != nil {
		return err
	}
	return wait.client.WaitUnavailable(ctx)
}

func Await(ctx context.Context, waits []DaemonWait) error {
	for _, wait := range waits {
		select {
		case <-wait.done:
		case <-ctx.Done():
			return fmt.Errorf("component daemon %d Wait unresolved: %w", wait.pid, ctx.Err())
		}
	}
	return nil
}

func (f *Owner) closeBorrowers() error {
	for _, endpoint := range f.endpoints {
		if endpoint.listener != nil {
			if err := endpoint.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				return err
			}
			<-endpoint.done
		}
	}
	for _, client := range f.clients {
		if err := client.Close(); err != nil {
			return err
		}
	}
	for _, td := range f.tasks {
		if err := td.Close(); err != nil {
			return err
		}
	}
	if f.store != nil {
		if err := f.store.Close(); err != nil {
			return err
		}
	}
	if f.rootDirectory != nil {
		return f.rootDirectory.Close()
	}
	return nil
}

func (f *Owner) checkPins(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.checkDirectory(); err != nil {
		return err
	}
	if f.store != nil {
		return checkComponentDirectory(f.rootDirectory, f.root)
	}
	return nil
}

func (f *Owner) checkDirectory() error {
	return checkComponentDirectory(f.directory, f.base)
}

func checkComponentDirectory(directory *os.File, path string) error {
	if directory == nil {
		return errors.New("component directory pin is unavailable")
	}
	held, err := directory.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !current.IsDir() || current.Mode()&os.ModeSymlink != 0 || !os.SameFile(held, current) {
		return errors.New("component directory identity changed")
	}
	return nil
}

func Pinned(base string, dir *os.File) *Owner {
	return &Owner{base: base, root: filepath.Join(base, "state"), directory: dir, lifetime: Finite}
}
func (f *Owner) Base() string              { return f.base }
func (f *Owner) Root() string              { return f.root }
func (f *Owner) Lifetime() Lifetime        { return f.lifetime }
func (f *Owner) RootID() string            { return f.store.RootID }
func (w DaemonWait) Done() <-chan struct{} { return w.done }
func (w DaemonWait) PID() int              { return w.pid }
func (f *Owner) TrackPending(done <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append(f.pending, done)
}

func (f *Owner) remove() error {
	if err := f.checkDirectory(); err != nil {
		return err
	}
	if err := f.directory.Close(); err != nil {
		return err
	}
	return os.RemoveAll(f.base)
}
