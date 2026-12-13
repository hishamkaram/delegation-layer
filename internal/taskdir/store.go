package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"golang.org/x/sys/unix"
)

// Store manages the root-level delegation store and task directories.
// maintenanceLockName is the store root's maintenance lock entry.
const maintenanceLockName = ".maintenance.lock"

type Store struct {
	predicates    predicate.Registry
	Root          string
	RootID        string
	rootHandle    *os.Root
	maintLock     *LockFile
	faultInjector FaultInjector
	mu            sync.Mutex
	closed        bool
}

func closeLockQuietly(l *LockFile) {
	if l == nil {
		return
	}
	if err := l.Close(); err != nil {
		return
	}
}

func closeRootHandleQuietly(r *os.Root) {
	if r == nil {
		return
	}
	if err := r.Close(); err != nil {
		return
	}
}

// SetFaultInjector sets the per-store fault injection hook.
func (s *Store) SetFaultInjector(injector FaultInjector) {
	s.faultInjector = injector
}

// FaultInjector returns the current fault injector.
func (s *Store) FaultInjector() FaultInjector {
	return s.faultInjector
}

func (s *Store) createNewRoot(cleanRoot string) error {
	return s.createNewRootContext(context.Background(), cleanRoot)
}

func (s *Store) createNewRootContext(ctx context.Context, cleanRoot string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rootID, idErr := randomid.NewRootID()
	if idErr != nil {
		return fmt.Errorf("generating root ID: %w", idErr)
	}
	rootRec := task.RootRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	data, mErr := marshalControlRecord(rootRec)
	if mErr != nil {
		return fmt.Errorf("marshaling root.json: %w", mErr)
	}
	committed, cleanupErr, cErr := s.stageReaderContext(ctx, cleanRoot, "root.json", bytes.NewReader(data), nil)
	if cErr != nil && !committed && !errors.Is(cErr, os.ErrExist) {
		return fmt.Errorf("committing root.json: %w", cErr)
	}
	if cleanupErr != nil {
		return fmt.Errorf("cleanup root.json: %w", cleanupErr)
	}
	if !committed && errors.Is(cErr, os.ErrExist) {
		// Another initializer chose the root identity. Stage cleanup has
		// synchronized the directory; validate and reuse that immutable winner.
		return s.loadExistingRootContext(ctx, filepath.Join(cleanRoot, "root.json"))
	}
	s.RootID = rootID
	return nil
}

func (s *Store) loadExistingRootContext(ctx context.Context, rootJSONPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, oErr := s.openFile(rootJSONPath, os.O_RDONLY)
	if oErr != nil {
		return fmt.Errorf("opening root.json: %w", oErr)
	}
	content, rErr := task.ReadControlRecord(f)
	closeFileQuietly(f)
	if rErr != nil {
		return fmt.Errorf("reading root.json: %w", rErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var rootRec task.RootRecord
	if dErr := task.DecodeStrict(content, &rootRec); dErr != nil {
		return fmt.Errorf("decoding root.json: %w", dErr)
	}
	if vErr := task.ValidateRootRecord(&rootRec); vErr != nil {
		return fmt.Errorf("validating root record: %w", vErr)
	}
	s.RootID = rootRec.RootID
	return nil
}

// InitStore initializes a state store at rootPath with root.json and .maintenance.lock.
func InitStore(rootPath string) (*Store, error) {
	return InitStoreWithPredicates(rootPath, predicate.Default())
}

func InitStoreWithPredicates(rootPath string, registry predicate.Registry) (*Store, error) {
	return InitStoreWithPredicatesContext(context.Background(), rootPath, registry)
}

// InitStoreWithPredicatesContext initializes a state store while preserving
// the caller's bounded setup context at every filesystem phase.
func InitStoreWithPredicatesContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(rootPath) {
		return nil, fmt.Errorf("state root must be an absolute path: %s", rootPath)
	}
	cleanRoot := filepath.Clean(rootPath)

	// Persist missing parents up to already existing ancestor
	if err := createDirectoriesWithAncestorBarrierContext(ctx, cleanRoot, nil); err != nil {
		return nil, fmt.Errorf("creating state root %s: %w", cleanRoot, err)
	}

	canonicalRoot, canonicalErr := filepath.EvalSymlinks(cleanRoot)
	if canonicalErr != nil {
		return nil, canonicalErr
	}
	cleanRoot = canonicalRoot
	s, rootExists, err := openStoreForInitializationContext(ctx, cleanRoot, registry)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			discardInitializedStore(s)
		}
	}()

	// Mandatory filesystem support and policy check before authority
	if pErr := s.ProbeFilesystemSupportContext(ctx); pErr != nil {
		return nil, fmt.Errorf("filesystem support check failed: %w", pErr)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	rootJSONPath := filepath.Join(cleanRoot, "root.json")
	if !rootExists {
		if err := s.createNewRootContext(ctx, cleanRoot); err != nil {
			return nil, err
		}
	} else if err := s.loadExistingRootContext(ctx, rootJSONPath); err != nil {
		return nil, err
	}
	keep = true
	return s, nil
}

func openStoreForInitializationContext(ctx context.Context, cleanRoot string, registry predicate.Registry) (*Store, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	rootHandle, err := os.OpenRoot(cleanRoot)
	if err != nil {
		return nil, false, fmt.Errorf("opening root handle for %s: %w", cleanRoot, err)
	}
	if err = ctx.Err(); err != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, false, err
	}
	tempStore := &Store{Root: cleanRoot, rootHandle: rootHandle}
	rootExists, rootErr := tempStore.entryExists(filepath.Join(cleanRoot, "root.json"))
	if rootErr != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, false, rootErr
	}
	if err = ctx.Err(); err != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, false, err
	}
	openLock := tempStore.openLock
	if rootExists {
		openLock = tempStore.openExistingLock
	}
	mLock, err := openLock(filepath.Join(cleanRoot, maintenanceLockName), LockLevelMaintenance)
	if err != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, false, fmt.Errorf("initializing maintenance lock: %w", err)
	}
	if err = ctx.Err(); err != nil {
		closeLockQuietly(mLock)
		closeRootHandleQuietly(rootHandle)
		return nil, false, err
	}
	s := &Store{predicates: registry, Root: cleanRoot, rootHandle: rootHandle, maintLock: mLock}
	s.maintLock.faultSource = s.FaultInjector
	return s, rootExists, nil
}

func discardInitializedStore(s *Store) {
	closeLockQuietly(s.maintLock)
	closeRootHandleQuietly(s.rootHandle)
}

// OpenStore opens an existing store at rootPath.
func OpenStore(rootPath string) (*Store, error) {
	return OpenStoreWithPredicates(rootPath, predicate.Default())
}

func OpenStoreWithPredicates(rootPath string, registry predicate.Registry) (*Store, error) {
	s, err := openStoreMetadata(rootPath, registry)
	if err != nil {
		return nil, err
	}
	if err = s.ProbeFilesystemSupport(); err != nil {
		return nil, errors.Join(fmt.Errorf("filesystem support check failed: %w", err), s.Close())
	}
	return s, nil
}

// OpenStoreWithPredicatesContext opens an existing store and bounds its probe
// by the caller's observation lifetime. It never initializes a missing store.
func OpenStoreWithPredicatesContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, err := openStoreMetadataContext(ctx, rootPath, registry)
	if err != nil {
		return nil, err
	}
	if err = s.ProbeFilesystemSupportContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("filesystem support check failed: %w", err), s.Close())
	}
	return s, nil
}

// OpenExistingStoreMetadataContext validates an existing root and opens only its
// existing maintenance lock. It creates nothing and supplies no filesystem
// support assurance. Upgrade preflight uses this for resident publication; a
// later explicitly authorized mutation must perform the normal support probe.
func OpenExistingStoreMetadataContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return openStoreMetadataContext(ctx, rootPath, registry)
}

func openStoreMetadata(rootPath string, registry predicate.Registry) (*Store, error) {
	return openStoreMetadataContext(context.Background(), rootPath, registry)
}

func openStoreMetadataContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	s, err := readExistingStoreMetadataContext(ctx, rootPath, registry)
	if err != nil {
		return nil, err
	}
	mLock, err := openExistingStoreMaintenanceLock(ctx, s)
	if err != nil {
		closeRootHandleQuietly(s.rootHandle)
		return nil, err
	}
	s.maintLock = mLock
	s.maintLock.faultSource = s.FaultInjector
	return s, nil
}

// readExistingStoreMetadataContext supplies only rooted validated reads. The
// ordinary opener adds maintenance ownership and probes before returning Store.
func readExistingStoreMetadataContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	cleanRoot, err := resolveExistingStoreRoot(ctx, rootPath)
	if err != nil {
		return nil, err
	}
	rootHandle, err := openExistingStoreRoot(ctx, cleanRoot)
	if err != nil {
		return nil, err
	}
	tempStore := &Store{Root: cleanRoot, rootHandle: rootHandle}
	rootRec, err := readStoreRootRecord(ctx, tempStore)
	if err != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, err
	}
	s := &Store{
		predicates: registry,
		Root:       cleanRoot,
		RootID:     rootRec.RootID,
		rootHandle: rootHandle,
	}
	return s, nil
}

func resolveExistingStoreRoot(ctx context.Context, rootPath string) (string, error) {
	if ctx == nil {
		return "", context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !filepath.IsAbs(rootPath) {
		return "", fmt.Errorf("state root must be an absolute path: %s", rootPath)
	}
	cleanRoot := filepath.Clean(rootPath)
	canonicalRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return canonicalRoot, nil
}

func openExistingStoreRoot(ctx context.Context, cleanRoot string) (*os.Root, error) {
	rootHandle, err := os.OpenRoot(cleanRoot)
	if err != nil {
		return nil, fmt.Errorf("opening root handle for %s: %w", cleanRoot, err)
	}
	if err = ctx.Err(); err != nil {
		closeRootHandleQuietly(rootHandle)
		return nil, err
	}
	return rootHandle, nil
}

func readStoreRootRecord(ctx context.Context, store *Store) (*task.RootRecord, error) {
	f, err := store.openFile(filepath.Join(store.Root, "root.json"), os.O_RDONLY)
	if err != nil {
		return nil, fmt.Errorf("opening root.json: %w", err)
	}
	content, readErr := task.ReadControlRecord(f)
	closeFileQuietly(f)
	if readErr != nil {
		return nil, fmt.Errorf("reading root.json: %w", readErr)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var rootRec task.RootRecord
	if err = task.DecodeStrict(content, &rootRec); err != nil {
		return nil, fmt.Errorf("decoding root.json: %w", err)
	}
	if err = task.ValidateRootRecord(&rootRec); err != nil {
		return nil, fmt.Errorf("validating root record: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return &rootRec, nil
}

func openExistingStoreMaintenanceLock(ctx context.Context, store *Store) (*LockFile, error) {
	mLock, err := store.openExistingLock(filepath.Join(store.Root, maintenanceLockName), LockLevelMaintenance)
	if err != nil {
		return nil, fmt.Errorf("opening maintenance lock: %w", err)
	}
	if err = ctx.Err(); err != nil {
		closeLockQuietly(mLock)
		return nil, err
	}
	return mLock, nil
}

// Close closes the store's lock files and root handle.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if err := s.maintLock.closeIdle(); err != nil {
		return err
	}
	s.closed = true
	return s.rootHandle.Close()
}

// ProbeFilesystemSupport verifies hardlinks, file/directory sync barriers,
// and flock support without allowlisting a filesystem type.
func (s *Store) ProbeFilesystemSupport() (resultErr error) {
	if err := s.maintLock.LockSHNonblocking(); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.probeFilesystemSupport(context.Background())
}

// ProbeFilesystemSupportContext waits for maintenance access only within ctx.
// Once a probe file is opened, its writes, barriers and cleanup remain owned.
func (s *Store) ProbeFilesystemSupportContext(ctx context.Context) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.probeFilesystemSupport(ctx)
}

func (s *Store) probeFilesystemSupport(ctx context.Context) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkPlatformFilesystemPolicy(s.Root); err != nil {
		return err
	}

	probeID, idErr := randomid.NewRandomID()
	if idErr != nil {
		return fmt.Errorf("filesystem probe id: %w", idErr)
	}
	probeParent := filepath.Join(s.Root, ".probe")
	probeDir := filepath.Join(probeParent, probeID)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.mkdirProbeScratch(probeParent, probeID); err != nil {
		return fmt.Errorf("filesystem probe mkdir: %w", err)
	}
	defer func() {
		rel, err := s.relative(probeDir)
		if err != nil {
			resultErr = errors.Join(resultErr, err)
			return
		}
		resultErr = errors.Join(resultErr, s.rootHandle.RemoveAll(rel))
	}()

	return s.probeFilesystemOperations(ctx, probeDir)
}

// mkdirProbeScratch creates this probe's private scratch directory. Scratch is
// never authority and is removed after the probe, so its directory entries are
// not made durable: only the file and hard-link barriers below are capability
// proof. The random leaf is created exclusively so one probe never adopts, and
// later removes, another probe's scratch.
func (s *Store) mkdirProbeScratch(parentPath, name string) error {
	if err := s.mkdirAt(s.Root, filepath.Base(parentPath)); err != nil {
		return err
	}
	parent, err := s.openDir(parentPath)
	if err != nil {
		return err
	}
	err = unix.Mkdirat(int(parent.Fd()), name, 0o700)
	closeFileQuietly(parent)
	if err != nil {
		return err
	}
	scratch, err := s.openDir(filepath.Join(parentPath, name))
	if err != nil {
		return err
	}
	closeFileQuietly(scratch)
	return nil
}

// openProbeLock creates the probe's lock inode exclusively and validates it like
// any private lock, without the durability barriers a persistent lock needs:
// the probe proves flock support, and the inode is deleted with its scratch.
func (s *Store) openProbeLock(path string) (*LockFile, error) {
	f, err := s.openFile(path, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR)
	if err != nil {
		return nil, err
	}
	lock, err := newLockFileHandle(f, path, LockLevelNone)
	if err != nil {
		return nil, err
	}
	lock.faultSource = s.FaultInjector
	return lock, nil
}

func (s *Store) probeFilesystemOperations(ctx context.Context, probeDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fPath := filepath.Join(probeDir, "probe.file")
	f, err := s.openFile(fPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return fmt.Errorf("filesystem probe open: %w", err)
	}
	if _, err := f.Write([]byte("probe")); err != nil {
		closeFileQuietly(f)
		return fmt.Errorf("filesystem probe write: %w", err)
	}
	if err := platformBarrierFile(f); err != nil {
		closeFileQuietly(f)
		return fmt.Errorf("filesystem probe file barrier: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("filesystem probe close: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	linkPath := filepath.Join(probeDir, "probe.link")
	if err := s.link(fPath, linkPath); err != nil {
		return fmt.Errorf("filesystem probe hardlink unsupported: %w", err)
	}

	if err := s.barrierDir(probeDir); err != nil {
		return fmt.Errorf("filesystem probe dir barrier: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// Verify flock support on probe lock
	probeLockPath := filepath.Join(probeDir, ".probe.lock")
	pLock, lErr := s.openProbeLock(probeLockPath)
	if lErr != nil {
		return fmt.Errorf("filesystem probe lock open: %w", lErr)
	}
	if shErr := pLock.LockSH(ctx); shErr != nil {
		closeLockQuietly(pLock)
		return fmt.Errorf("filesystem probe lock SH: %w", shErr)
	}
	if uErr := pLock.Unlock(); uErr != nil {
		closeLockQuietly(pLock)
		return fmt.Errorf("filesystem probe unlock: %w", uErr)
	}
	closeLockQuietly(pLock)

	return nil
}
