package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/inspectionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/canonicalrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/journalproof"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"

	"golang.org/x/sys/unix"
)

// ControlDir stores nonsecret inspection records outside ordinary tasks. It
// reuses Store's rooted access and durability algorithm. Close it before Store.
// The caller owns record schemas and must never supply native credential data.
type ControlDir struct {
	store *Store
	dir   string
	lock  *filelease.LockFile

	mu        sync.Mutex
	idle      *sync.Cond
	closeDone chan struct{}
	closeErr  error
	active    int
	closed    bool
}

// controlOperationLockName is the lock file every control directory holds.
const controlOperationLockName = ".operation.lock"

// OpenInspection opens the one inspection operation associated with a task ID.
// It never creates an ordinary task or grants submission/start authority.
func (s *Store) OpenInspection(taskID string, create bool) (*ControlDir, error) {
	return s.OpenInspectionContext(context.Background(), taskID, create)
}

// OpenInspectionContext retains the caller deadline while acquiring maintenance.
func (s *Store) OpenInspectionContext(ctx context.Context, taskID string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "inspections", taskID), create)
}

// TryOpenInspectionContext opens only an existing inspection directory. It
// attempts maintenance once and never waits for a conflicting owner.
func (s *Store) TryOpenInspectionContext(ctx context.Context, taskID string) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	return s.tryOpenControlDirContext(ctx, filepath.Join(s.Root, "inspections", taskID))
}

// OpenInspectionGroup opens the root-scoped supervisor group journal. Its
// records, rather than its directory name, bind the selected daemon identity.
func (s *Store) OpenInspectionGroup(create bool) (*ControlDir, error) {
	return s.OpenInspectionGroupContext(context.Background(), create)
}

// OpenInspectionGroupContext preserves the caller deadline while opening the
// root-scoped supervisor group journal.
func (s *Store) OpenInspectionGroupContext(ctx context.Context, create bool) (*ControlDir, error) {
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "inspection-group"), create)
}

// OpenInspectionGroupGeneration opens an immutable successor journal for a
// changed supervisor identity. The legacy inspection-group directory remains
// untouched so its evidence can still be audited or recovered independently.
func (s *Store) OpenInspectionGroupGeneration(generation string, create bool) (*ControlDir, error) {
	return s.OpenInspectionGroupGenerationContext(context.Background(), generation, create)
}

// OpenInspectionGroupGenerationContext preserves the caller deadline while
// opening a supervisor-identity successor journal.
func (s *Store) OpenInspectionGroupGenerationContext(ctx context.Context, generation string, create bool) (*ControlDir, error) {
	if !inspectionpath.ValidGeneration(generation) {
		return nil, fmt.Errorf("%w: invalid inspection group generation", task.ErrEvidenceFault)
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, inspectionpath.GenerationPrefix+generation), create)
}

// OpenRunnerRepair opens root-scoped receipts for completed managed-runner
// repair transitions. These receipts are evidence only; they grant neither
// task submission nor worker-start authority.
func (s *Store) OpenRunnerRepair(create bool) (*ControlDir, error) {
	return s.OpenRunnerRepairContext(context.Background(), create)
}

// OpenRunnerRepairContext preserves the caller deadline while opening the
// root-scoped managed-runner repair receipt directory.
func (s *Store) OpenRunnerRepairContext(ctx context.Context, create bool) (*ControlDir, error) {
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "runner-repair"), create)
}

func (s *Store) openControlDirContext(ctx context.Context, path string, create bool) (result *ControlDir, err error) {
	return s.openControlDirWithWaitContext(ctx, path, create, false)
}

func (s *Store) tryOpenControlDirContext(ctx context.Context, path string) (*ControlDir, error) {
	return s.openControlDirWithWaitContext(ctx, path, false, true)
}

func (s *Store) openControlDirWithWaitContext(ctx context.Context, path string, create, nonblocking bool) (result *ControlDir, err error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	lockMaintenance := s.maintLock.LockSH
	if nonblocking {
		lockMaintenance = s.maintLock.LockSHNonblockingContext
	}
	if err = lockMaintenance(ctx); err != nil {
		return nil, err
	}
	defer func() {
		if nonblocking {
			s.finishConnectorMaintenance(&err)
		} else {
			err = errors.Join(err, s.maintLock.Unlock())
		}
		if err != nil && result != nil {
			if nonblocking {
				err = result.CloseWithError(err)
			} else {
				err = errors.Join(err, result.Close())
			}
			result = nil
		}
	}()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if create {
		if err = s.mkdirContext(ctx, path, s.faultInjector); err != nil {
			return nil, err
		}
	}
	open := s.openExistingLock
	if create {
		open = s.openLock
	}
	lock, err := open(filepath.Join(path, controlOperationLockName), filelease.LockLevelAdmission)
	if err != nil {
		return nil, err
	}
	d := &ControlDir{store: s, dir: path, lock: lock, closeDone: make(chan struct{})}
	d.idle = sync.NewCond(&d.mu)
	return d, nil
}

// WithLock serializes a bounded record transaction. fn must not start commands
// or wait on external operations. No authority follows from acquiring this lock;
// submission and worker start each require a newly created immutable guard.
// Use the scoped transaction argument for all record operations in fn so Close
// can reject unrelated calls without interrupting this transaction.
func (d *ControlDir) WithLock(ctx context.Context, fn func(*ControlTransaction) error) (err error) {
	return d.withLock(ctx, fn, false, false)
}

// TryWithLock gives one transaction the existing maintenance and operation
// leases without waiting for a conflicting owner. It creates no lock or record.
func (d *ControlDir) TryWithLock(ctx context.Context, fn func(*ControlTransaction) error) error {
	return d.withLock(ctx, fn, true, false)
}

// TryObserve runs an observing transaction under the same nonblocking leases
// as TryWithLock. It syncs nothing and cannot write, so it suits a report of
// current records. A caller that acts on what it read uses TryWithLock.
func (d *ControlDir) TryObserve(ctx context.Context, fn func(*ControlTransaction) error) error {
	return d.withLock(ctx, fn, true, true)
}

// ControlReading says what a reader does with the records it reads. The zero
// value proves them, so a reader that names no reading is safe to act on.
type ControlReading int

const (
	// ProveControlReads is for a caller that acts on what it read.
	ProveControlReads ControlReading = iota
	// ObserveControlReads is for a report of current records: it syncs
	// nothing and its result grants nothing.
	ObserveControlReads
)

// TryRead runs a nonblocking transaction for a reader whose callers both
// report and act: TryObserve for ObserveControlReads, TryWithLock otherwise.
func (d *ControlDir) TryRead(ctx context.Context, reading ControlReading, fn func(*ControlTransaction) error) error {
	return d.withLock(ctx, fn, true, reading == ObserveControlReads)
}

// ReadWithLock is the waiting form of TryRead: an observing transaction for
// ObserveControlReads, WithLock otherwise.
func (d *ControlDir) ReadWithLock(ctx context.Context, reading ControlReading, fn func(*ControlTransaction) error) error {
	return d.withLock(ctx, fn, false, reading == ObserveControlReads)
}

// ControlValue runs read in one transaction through run, such as a method
// value of WithLock or TryRead, and returns its value only when the
// transaction and its final proof succeed. Otherwise it returns the zero
// value beside the error, so no record, count or verdict decided from
// unproven reads reaches the caller. A provisional verdict, such as a
// different winner, belongs in T; the caller classifies it after success.
func ControlValue[T any](run func(func(*ControlTransaction) error) error, read func(*ControlTransaction) (T, error)) (T, error) {
	var zero T
	if read == nil {
		return zero, errors.New("missing control transaction")
	}
	var value T
	err := run(func(tx *ControlTransaction) error {
		var readErr error
		value, readErr = read(tx)
		return readErr
	})
	if err != nil {
		return zero, err
	}
	return value, nil
}

func (d *ControlDir) withLock(ctx context.Context, fn func(*ControlTransaction) error, nonblocking, observing bool) (err error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	if err = d.begin(); err != nil {
		return err
	}
	defer d.end()
	tx := &ControlTransaction{d: d, ctx: ctx, observing: observing}
	tx.idle = sync.NewCond(&tx.mu)
	if fn == nil {
		return errors.New("missing control transaction")
	}
	lockMaintenance, lockOperation := d.store.maintLock.LockSH, d.lock.LockEX
	if nonblocking {
		lockMaintenance = d.store.maintLock.LockSHNonblockingContext
		lockOperation = d.lock.LockEXNonblockingContext
	}
	if err = lockMaintenance(ctx); err != nil {
		return err
	}
	var cleanup *ControlObservationCleanupError
	if nonblocking {
		cleanup = &ControlObservationCleanupError{control: d, maintenanceHeld: true}
		defer func() { err = cleanup.releaseWithError(err) }()
	} else {
		defer func() { err = errors.Join(err, controlUnlockError(d.store.maintLock.Unlock())) }()
	}
	if err = lockOperation(ctx); err != nil {
		return err
	}
	if nonblocking {
		cleanup.operationHeld = true
	} else {
		defer func() { err = errors.Join(err, controlUnlockError(d.lock.Unlock())) }()
	}
	// Drain scoped operations before releasing either lock. A callback may
	// hand a transaction method to a bounded helper goroutine; releasing the
	// operation lock first would let the next transaction overlap that write.
	defer tx.finish()
	err = fn(tx)
	tx.finish()
	// The result, an error included, was decided from the verified records,
	// so it reaches the caller only with those records proven. A refusal may
	// rest on a pending listing, which is counted first. A failed proof
	// releases only itself and the faults marked independent.
	if journalproof.Provisional(err, tx.marked) {
		tx.noteListing()
	}
	if proveErr := tx.prove(); proveErr != nil {
		return journalproof.Failed(proveErr, err, tx.marked)
	}
	return err
}

// Unlock is independent of caller cancellation. The blocking path retains a
// failed lease even when its only reported cause is a context error.
func controlUnlockError(err error) error {
	if prooferr.ContextInterruptionOnly(err) {
		return errors.Join(err, errors.New("control transaction lease release failed"))
	}
	return err
}

// Put creates one bounded canonical record. An identical existing winner
// returns created=false; a conflicting winner is an evidence fault. Guard
// consumers must require created=true AND err=nil before an external action.
func (d *ControlDir) Put(name string, record any) (created bool, err error) {
	return d.PutContext(context.Background(), name, record)
}

// PutContext preserves the caller's lifetime while waiting for maintenance.
// Once staging starts, its durability and cleanup work remain joined.
func (d *ControlDir) PutContext(ctx context.Context, name string, record any) (created bool, err error) {
	if err = d.begin(); err != nil {
		return false, err
	}
	defer d.end()
	data, err := recordcodec.EncodePut(name, record)
	if err != nil {
		return false, err
	}
	return d.put(ctx, name, data, d.verifyCanonicalRecord, keepFault)
}

// put stages one record. An existing winner is judged by verifyWinner, which
// proves it before either verdict. mark labels the staging, cleanup and
// publication faults, before they are joined with that verdict.
func (d *ControlDir) put(ctx context.Context, name string, data []byte, verifyWinner func(name string, data []byte) error, mark func(error) error) (created bool, err error) {
	created, cleanupErr, commitErr := d.store.stageReaderContext(ctx, d.dir, name, bytes.NewReader(data), d.store.faultInjector)
	if stageoutcome.Winner(commitErr, cleanupErr) {
		return false, prooferr.JoinOutcome(mark(cleanupErr), verifyWinner(name, data))
	}
	return created, prooferr.JoinOutcome(mark(cleanupErr), mark(commitErr))
}

// keepFault leaves a fault outside any transaction as it is.
func keepFault(err error) error { return err }

func (d *ControlDir) verifyCanonicalRecord(name string, data []byte) error {
	return d.store.verifyCanonicalControlRecord(d.dir, name, data)
}

// verifyCanonicalControlRecord proves an existing record before either
// verdict: a winner a crash could still remove is neither a match nor a
// conflict. Content it could not read decides nothing and proves nothing.
func (s *Store) verifyCanonicalControlRecord(dir, name string, data []byte) error {
	comparison := s.compareCanonicalControlRecord(dir, name, data)
	if !comparison.Read {
		return comparison.UnreadFault()
	}
	if proofErr := s.proveControlDirectory(dir); proofErr != nil {
		return errors.Join(proofErr, comparison.Fault)
	}
	return errors.Join(comparison.Verdict, comparison.Fault)
}

// compareCanonicalControlRecord reads the saved record up to the
// control-record bound, so a longer valid record is a readable difference,
// and one beyond the bound is an oversized one, never a read failure. It
// proves no durability.
func (s *Store) compareCanonicalControlRecord(dir, name string, data []byte) canonicalrecord.Comparison {
	file, err := s.openFile(filepath.Join(dir, name), unix.O_RDONLY)
	if err != nil {
		return canonicalrecord.Comparison{Fault: err}
	}
	saved, readErr := boundedio.ReadControlRecord(file)
	closeErr := file.Close()
	return canonicalrecord.Compare(name, saved, data, readErr, closeErr)
}

// proveControlDirectory makes every record already read from a control
// directory durable: each was linked before it was read, so one barrier of
// the directory and of its own entry covers them all. The original writer
// may have linked a record before a failed barrier; this reestablishes it
// and never grants a fresh guard. A failed barrier is uncertain durability
// with its cause, never an evidence fault: the records it covers were valid.
func (s *Store) proveControlDirectory(dir string) error {
	if err := s.barrierDirectoryEntry(dir, filepath.Dir(dir), s.faultInjector); err != nil {
		return recordfault.Barrier("control directory proof", err)
	}
	return nil
}

// recordNamesContext lists the entries of the folder without the files that
// Delegate can never have written there. The folder's owner judges every name.
func (d *ControlDir) recordNamesContext(ctx context.Context) (names []string, resultErr error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	directory, err := d.store.openDir(d.dir)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	names, err = directory.Readdirnames(-1)
	return strayfile.Drop(directory, names), errors.Join(err, ctx.Err())
}

// ObserveImmutableRecord reads one create-once record for a report. It
// takes neither lock and issues no barrier, so a concurrent transaction
// cannot delay the report, and its result grants nothing. A record that can
// change keeps its transaction; an acting reader keeps ProveControlReads.
func (d *ControlDir) ObserveImmutableRecord(ctx context.Context, name string, record any) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.begin(); err != nil {
		return err
	}
	defer d.end()
	return d.read(name, record)
}

func (d *ControlDir) read(name string, record any) error {
	if err := recordcodec.ValidateName(name); err != nil {
		return err
	}
	return d.store.readRecord(filepath.Join(d.dir, name), record)
}

// Keep the existing message and os.ErrClosed cause while distinguishing a
// refused handle from an unrelated descriptor failure during a transaction.
var errControlDirClosed = fmt.Errorf("%w", os.ErrClosed)

// ControlDirClosed reports a refusal at entry because Close already began.
func ControlDirClosed(err error) bool {
	return errors.Is(err, errControlDirClosed)
}

func (d *ControlDir) begin() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errControlDirClosed
	}
	d.active++
	return nil
}

func (d *ControlDir) end() {
	d.mu.Lock()
	d.active--
	if d.active == 0 && d.idle != nil {
		d.idle.Broadcast()
	}
	d.mu.Unlock()
}

// Close waits for in-flight operations to release this handle, then releases
// the stable operation lock without unlinking it. Once Close begins, new
// operations fail before validating or writing any record.
func (d *ControlDir) Close() error {
	d.mu.Lock()
	if d.closeDone == nil {
		d.closeDone = make(chan struct{})
	}
	if d.closed {
		return d.retryCloseLocked()
	}
	d.closed = true
	for d.active > 0 {
		d.idle.Wait()
	}
	done := d.closeDone
	d.mu.Unlock()

	return d.finishClose(done)
}

// The caller holds mu. Exactly one closer retries a completed failed close;
// concurrent callers wait for that attempt rather than racing its descriptor.
func (d *ControlDir) retryCloseLocked() error {
	for {
		done := d.closeDone
		d.mu.Unlock()
		<-done
		d.mu.Lock()
		if done != d.closeDone {
			continue
		}
		if d.closeErr == nil {
			d.mu.Unlock()
			return nil
		}
		d.closeDone = make(chan struct{})
		done = d.closeDone
		d.mu.Unlock()
		return d.finishClose(done)
	}
}

func (d *ControlDir) finishClose(done chan struct{}) error {
	err := d.lock.Close()
	d.mu.Lock()
	d.closeErr = err
	close(done)
	d.mu.Unlock()
	return err
}
