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

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/rootpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

// maintenanceLockName is the store root's maintenance lock entry.
const maintenanceLockName = ".maintenance.lock"

// Store manages the root-level delegation store and task directories.
type Store struct {
	predicates    predicate.Registry
	Root          string
	RootID        string
	rootHandle    *os.Root
	maintLock     *filelease.LockFile
	faultInjector FaultInjector
	mu            sync.Mutex
	closed        bool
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
	rootRec := rootrecord.RootRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	data, mErr := recordcodec.MarshalControl(rootRec)
	if mErr != nil {
		return fmt.Errorf("marshaling root.json: %w", mErr)
	}
	committed, cleanupErr, cErr := s.stageReaderContext(ctx, cleanRoot, "root.json", bytes.NewReader(data), nil)
	if cErr != nil && !committed && !stageoutcome.Winner(cErr, cleanupErr) {
		return fmt.Errorf("committing root.json: %w", prooferr.JoinOutcome(cErr, cleanupErr))
	}
	if cleanupErr != nil {
		return fmt.Errorf("cleanup root.json: %w", cleanupErr)
	}
	if !committed && stageoutcome.Winner(cErr, cleanupErr) {
		// Another initializer chose the root identity. Stage cleanup has
		// synchronized the directory; validate and reuse that immutable winner.
		return s.loadExistingRootContext(ctx)
	}
	s.RootID = rootID
	return nil
}

func (s *Store) loadExistingRootContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return err
	}
	s.RootID = record.RootID
	return nil
}

// A store under construction has no borrowers. Its maintenance lock is
// published only after the required probes and root operations complete.
type openingStore struct {
	*Store
	maintenance *filelease.Opening
}

func (s *openingStore) finish(err error) (*Store, error) {
	if err == nil {
		if _, err = s.maintenance.Publish(); err == nil {
			return s.Store, nil
		}
	}
	return nil, prooferr.JoinOutcome(err, s.maintenance.Discard(), s.rootHandle.Close())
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
	cleanRoot, err := rootpath.Ensure(ctx, rootPath)
	if err != nil {
		return nil, rootrefusal.Directory(err)
	}
	s, rootExists, err := openStoreForInitializationContext(ctx, cleanRoot, registry)
	if err != nil {
		return nil, err
	}
	// Mandatory filesystem support and policy check before authority.
	if err = s.ProbeFilesystemSupportContext(ctx); err != nil {
		return s.finish(fmt.Errorf("filesystem support check failed: %w", err))
	}
	if err = ctx.Err(); err != nil {
		return s.finish(err)
	}
	if !rootExists {
		err = s.createNewRootContext(ctx, cleanRoot)
	} else {
		err = s.loadExistingRootContext(ctx)
	}
	return s.finish(err)
}

func openStoreForInitializationContext(ctx context.Context, cleanRoot string, registry predicate.Registry) (*openingStore, bool, error) {
	rootHandle, err := rootpath.Open(ctx, cleanRoot)
	if err != nil {
		return nil, false, rootrefusal.Directory(err)
	}
	s := &Store{Root: cleanRoot, rootHandle: rootHandle}
	rootExists, err := s.entryExists(filepath.Join(cleanRoot, "root.json"))
	if err != nil {
		return nil, false, errors.Join(rootrefusal.Record(err), rootHandle.Close())
	}
	if err = ctx.Err(); err != nil {
		return nil, false, errors.Join(err, rootHandle.Close())
	}
	opening, err := s.openRootedLock(filepath.Join(cleanRoot, maintenanceLockName), filelease.LockLevelMaintenance, !rootExists, s.lockHooks)
	if err != nil {
		return nil, false, errors.Join(rootrefusal.Lock(fmt.Errorf("initializing maintenance lock: %w", err)), rootHandle.Close())
	}
	if err = ctx.Err(); err != nil {
		return nil, false, errors.Join(err, opening.Discard(), rootHandle.Close())
	}
	s.predicates, s.maintLock = registry, opening.Borrow()
	return &openingStore{Store: s, maintenance: opening}, rootExists, nil
}

// OpenStore opens an existing store at rootPath.
func OpenStore(rootPath string) (*Store, error) {
	return OpenStoreWithPredicates(rootPath, predicate.Default())
}

func OpenStoreWithPredicates(rootPath string, registry predicate.Registry) (*Store, error) {
	s, err := openStoreMetadataContext(context.Background(), rootPath, registry)
	if err != nil {
		return nil, err
	}
	if err = s.ProbeFilesystemSupport(); err != nil {
		return s.finish(fmt.Errorf("filesystem support check failed: %w", err))
	}
	return s.finish(nil)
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
		return s.finish(fmt.Errorf("filesystem support check failed: %w", err))
	}
	return s.finish(nil)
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
	s, err := openStoreMetadataContext(ctx, rootPath, registry)
	if err != nil {
		return nil, err
	}
	return s.finish(nil)
}

func openStoreMetadataContext(ctx context.Context, rootPath string, registry predicate.Registry) (*openingStore, error) {
	s, err := readExistingStoreMetadataContext(ctx, rootPath, registry)
	if err != nil {
		return nil, err
	}
	opening, err := openExistingStoreMaintenanceLock(ctx, s, s.lockHooks)
	if err != nil {
		return nil, errors.Join(err, s.rootHandle.Close())
	}
	s.maintLock = opening.Borrow()
	return &openingStore{Store: s, maintenance: opening}, nil
}

// readExistingStoreMetadataContext supplies only rooted validated reads. The
// ordinary opener adds maintenance ownership and probes before returning Store.
func readExistingStoreMetadataContext(ctx context.Context, rootPath string, registry predicate.Registry) (*Store, error) {
	cleanRoot, err := rootpath.Existing(ctx, rootPath)
	if err != nil {
		return nil, rootrefusal.Directory(err)
	}
	rootHandle, err := rootpath.Open(ctx, cleanRoot)
	if err != nil {
		return nil, rootrefusal.Directory(err)
	}
	tempStore := &Store{Root: cleanRoot, rootHandle: rootHandle}
	rootRec, err := readStoreRootRecord(ctx, tempStore)
	if err != nil {
		return nil, errors.Join(err, rootHandle.Close())
	}
	s := &Store{
		predicates: registry,
		Root:       cleanRoot,
		RootID:     rootRec.RootID,
		rootHandle: rootHandle,
	}
	return s, nil
}

func readStoreRootRecord(ctx context.Context, store *Store) (*rootrecord.RootRecord, error) {
	f, err := store.openFile(filepath.Join(store.Root, "root.json"), os.O_RDONLY)
	if err != nil {
		return nil, rootrefusal.Record(fmt.Errorf("opening root.json: %w", err))
	}
	content, readErr := boundedio.ReadControlRecord(f)
	if readErr = errors.Join(readErr, f.Close()); readErr != nil {
		return nil, fmt.Errorf("reading root.json: %w", readErr)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var rootRec rootrecord.RootRecord
	if err = controlrecord.DecodeStrict(content, &rootRec); err != nil {
		return nil, rootrefusal.Content(fmt.Errorf("decoding root.json: %w", err))
	}
	if err = rootrecord.ValidateRootRecord(&rootRec); err != nil {
		return nil, rootrefusal.Content(fmt.Errorf("validating root record: %w", err))
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return &rootRec, nil
}

func openExistingStoreMaintenanceLock(ctx context.Context, store *Store, hooks func() filelease.LockFaultInjector) (*filelease.Opening, error) {
	mLock, err := store.openRootedLock(filepath.Join(store.Root, maintenanceLockName), filelease.LockLevelMaintenance, false, hooks)
	if err != nil {
		return nil, rootrefusal.Lock(fmt.Errorf("opening maintenance lock: %w", err))
	}
	if err = ctx.Err(); err != nil {
		return nil, errors.Join(err, mLock.Discard())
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
	if err := s.maintLock.CloseIdle(); err != nil {
		return err
	}
	s.closed = true
	return s.rootHandle.Close()
}
