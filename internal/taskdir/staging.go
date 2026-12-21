package taskdir

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"

	"golang.org/x/sys/unix"
)

// stageAndCommit stages bytes using create-once publication. Callers enforce
// record-specific limits; control records use recordcodec.MarshalControl.
func (s *Store) stageAndCommit(dirPath, filename string, data []byte, injector FaultInjector) (bool, error, error) {
	return s.stageReader(dirPath, filename, bytes.NewReader(data), injector)
}

func (s *Store) stageReader(dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	return s.stageReaderContext(context.Background(), dirPath, filename, reader, injector)
}

func (s *Store) stageReaderContext(ctx context.Context, dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return false, nil, err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return false, nil, err
	}
	// A caller can resolve a lost link race by proving the winner. It must
	// still see a failed lease release even when the winner matches.
	defer func() { cleanupErr = prooferr.JoinOutcome(cleanupErr, s.maintLock.Unlock()) }()
	return s.stageReaderOwnedContext(ctx, dirPath, filename, reader, injector)
}

// The caller retains maintenance SH or EX through publication and cleanup.
func (s *Store) stageReaderOwnedContext(ctx context.Context, dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	return s.stageReaderOwned(ctx, dirPath, filename, reader, injector, false)
}

// stageDerivedReaderOwnedContext publishes a derived record whose failed
// publication must leave no stage behind: its caller drops the failure and
// retries later, so a retained stage would accumulate on every attempt. The
// stage is this attempt's own file; removing it never touches the destination.
func (s *Store) stageDerivedReaderOwnedContext(ctx context.Context, dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	return s.stageReaderOwned(ctx, dirPath, filename, reader, injector, true)
}

func (s *Store) stageReaderOwned(ctx context.Context, dirPath, filename string, reader io.Reader, injector FaultInjector, removeFailedStage bool) (committed bool, cleanupErr, resultErr error) {
	if err := ctx.Err(); err != nil {
		return false, nil, err
	}
	if filename == "." || filename == ".." || filepath.Base(filename) != filename {
		return false, nil, errors.New("unsafe record basename")
	}
	dir, err := s.openDir(dirPath)
	if err != nil {
		return false, nil, err
	}
	defer func() {
		cleanupErr, resultErr = prooferr.SeparateCleanup(prooferr.JoinOutcome(cleanupErr, dir.Close()), resultErr)
	}()
	id, err := randomid.NewRandomID()
	if err != nil {
		return false, nil, err
	}
	stage := filepath.Join(dirPath, stagename.Name(id))
	dest := filepath.Join(dirPath, filename)
	f, err := s.openStageContext(ctx, stage, dest, injector)
	if err != nil {
		return false, nil, err
	}
	if err = stagefile.WriteReader(f, reader, dest, injector); err != nil {
		err = errors.Join(err, f.Close())
		return false, s.removeFailedStage(removeFailedStage, stage, dest, injector), err
	}
	if err = stagefile.BarrierAndClose(f, dest, injector); err != nil {
		return false, s.removeFailedStage(removeFailedStage, stage, dest, injector), err
	}
	committed, linked, cleanupErr, resultErr := s.commitStage(stage, dest, injector)
	if linked {
		// commitStage already removed this attempt's stage, or reported why
		// it could not, before the barrier that covers both names.
		return committed, cleanupErr, resultErr
	}
	if !stageoutcome.Collision(resultErr) {
		cleanupErr = errors.Join(cleanupErr, s.removeFailedStage(removeFailedStage, stage, dest, injector))
	}
	if stageoutcome.Collision(resultErr) {
		// stageReader owns this newly created stage. A competing publisher
		// owns dest, so clean only this attempt's stage before returning the
		// publication race to the caller for winner verification.
		cleanupErr = prooferr.JoinOutcome(cleanupErr, s.cleanupPublication(stage, dest, injector, true))
	}
	return committed, cleanupErr, resultErr
}

// removeFailedStage removes this attempt's own stage after a failed
// publication when the caller asked for it; otherwise the stage is retained.
func (s *Store) removeFailedStage(remove bool, stage, dest string, injector FaultInjector) error {
	if !remove {
		return nil
	}
	return s.cleanupStage(stage, dest, injector)
}

// openStageContext observes cancellation at the staging boundary. Once
// creation starts, the caller retains ownership through writes and barriers.
func (s *Store) openStageContext(ctx context.Context, stage, dest string, injector FaultInjector) (*os.File, error) {
	if observer, ok := injector.(StageCreateInjector); ok {
		if err := observer.OnBeforeStageCreate(stage, dest); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.createStage(stage, dest, injector)
}

func (s *Store) createStage(stage, dest string, injector FaultInjector) (*os.File, error) {
	f, created, err := s.openPrivateFile(stage, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY)
	if err != nil && created {
		return nil, prooferr.JoinOutcome(err, s.cleanupStage(stage, dest, injector))
	}
	return f, err
}

// commitStage publishes one synced and closed stage under the Durability
// Algorithm: link the destination, unlink only this attempt's stage, then one
// destination-directory barrier covers both names. Success is reported only
// after that barrier. linked reports that the destination name was created,
// so callers never unlink the stage a second time.
func (s *Store) commitStage(stage, dest string, injector FaultInjector) (committed, linked bool, cleanupErr, resultErr error) {
	dirPath := filepath.Dir(dest)
	if injector != nil {
		if err := injector.OnLink(stage, dest); err != nil {
			return false, false, nil, err
		}
	}
	cleanupErr, linkErr := s.link(stage, dest)
	if linkErr != nil {
		return false, false, cleanupErr, stageoutcome.LinkError(linkErr)
	}
	cleanupErr = prooferr.JoinOutcome(cleanupErr, s.unlinkStage(stage, dest, injector))
	if injector != nil {
		if err := injector.OnPostLinkDirBarrier(dest); err != nil {
			cleanupErr, resultErr = prooferr.SeparateCleanup(cleanupErr, recordfault.Barrier("", err))
			return false, true, cleanupErr, resultErr
		}
	}
	if err := s.barrierDir(dirPath); err != nil {
		cleanupErr, resultErr = prooferr.SeparateCleanup(cleanupErr, recordfault.Barrier("", err))
		return false, true, cleanupErr, resultErr
	}
	if injector != nil {
		if err := injector.OnAfterLinkDirBarrier(dest); err != nil {
			return true, true, errors.Join(cleanupErr, err), nil
		}
	}
	return true, true, cleanupErr, nil
}

// CleanupDestinationInjector receives the authoritative destination before
// cleanup hooks. A payload cleanup can never impersonate outcome cleanup.
type CleanupDestinationInjector interface {
	OnCleanupDestination(destination, stage string) error
}

// cleanupStage removes this attempt's unpublished stage and barriers its
// directory. A losing EEXIST publisher's barrier also repairs the durability of
// a winner whose own publisher stopped before its barrier, so the barrier is
// attempted even when the unlink fails; both failures are reported.
func (s *Store) cleanupStage(stage, dest string, inj FaultInjector) error {
	return s.cleanupPublication(stage, dest, inj, false)
}

func (s *Store) cleanupPublication(stage, dest string, inj FaultInjector, winner bool) error {
	unlinkErr := s.unlinkStage(stage, dest, inj)
	dir := filepath.Dir(stage)
	var err error
	if inj != nil {
		err = inj.OnCleanupDirBarrier(dir)
	}
	if err == nil {
		err = s.barrierDir(dir)
	}
	if winner && err != nil {
		err = recordfault.Barrier("existing winner", err)
	}
	return prooferr.JoinOutcome(unlinkErr, err)
}

// unlinkStage removes only this attempt's stage name. The caller owns the
// directory barrier that makes the removal durable. A failure carries
// task.ErrStageCleanup, so a caller whose later attempt finds the record
// durable can still report the orphaned stage, which every reader ignores.
func (s *Store) unlinkStage(stage, dest string, inj FaultInjector) error {
	if observer, ok := inj.(CleanupDestinationInjector); ok {
		if err := observer.OnCleanupDestination(dest, stage); err != nil {
			return stageoutcome.Cleanup(err)
		}
	}
	if inj != nil {
		if err := inj.OnCleanupUnlink(stage); err != nil {
			return stageoutcome.Cleanup(err)
		}
	}
	closeErr, unlinkErr := s.unlink(stage)
	return prooferr.JoinOutcome(stageoutcome.Cleanup(unlinkErr), closeErr)
}

// independentRecord is one immutable record of a batch whose records do not
// depend on each other's durability.
type independentRecord struct {
	name string
	data []byte
}

// publishIndependentRecordsContext publishes records into one directory with
// the Durability Algorithm per record, sharing work across the batch: every
// stage is written before any stage barrier, so one journal commit can cover
// their content, and one destination-directory barrier covers every link and
// stage removal. Each record keeps its own file barrier, close and create-once
// link. Records are attempted in order; at the first cancellation or failure
// the accepted prefix is still published under that one barrier and the error
// is returned, matching sequential publication. Unpublished stages of this
// call are removed under the same barrier. Success is reported only after it.
func (s *Store) publishIndependentRecordsContext(ctx context.Context, dirPath string, records []independentRecord) (cleanupErr, resultErr error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.publishIndependentRecordsOwned(ctx, dirPath, records, s.faultInjector)
}

type batchStage struct {
	stage, dest string
	file        *os.File
}

func (s *Store) publishIndependentRecordsOwned(ctx context.Context, dirPath string, records []independentRecord, injector FaultInjector) (cleanupErr, resultErr error) {
	for _, record := range records {
		if record.name == "." || record.name == ".." || filepath.Base(record.name) != record.name {
			return nil, errors.New("unsafe record basename")
		}
	}
	dir, err := s.openDir(dirPath)
	if err != nil {
		return nil, err
	}
	defer func() {
		cleanupErr, resultErr = prooferr.SeparateCleanup(prooferr.JoinOutcome(cleanupErr, dir.Close()), resultErr)
	}()
	stages, created, stopErr := s.writeBatchStages(ctx, dirPath, records, injector)
	accepted, err := barrierBatchStages(stages, injector)
	stopErr = errors.Join(stopErr, err)
	linked, cleanupErr, err := s.linkBatchStages(stages[:accepted], injector)
	stopErr = errors.Join(stopErr, err)
	for _, staged := range stages {
		cleanupErr = errors.Join(cleanupErr, s.unlinkStage(staged.stage, staged.dest, injector))
	}
	if !created {
		return cleanupErr, stopErr
	}
	if barrierErr := s.barrierLinkedBatch(dirPath, stages[:linked], injector); barrierErr != nil {
		return nil, prooferr.JoinOutcome(cleanupErr, stopErr, barrierErr)
	}
	for _, staged := range stages[:linked] {
		if injector != nil {
			if err = injector.OnAfterLinkDirBarrier(staged.dest); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
	}
	return cleanupErr, stopErr
}

// barrierBatchStages barriers and closes each written stage in order and
// returns the length of the accepted prefix: the stages before the first
// failed barrier. Every stage's descriptor is closed either way.
func barrierBatchStages(stages []batchStage, injector FaultInjector) (int, error) {
	accepted := len(stages)
	var stopErr error
	for index := range stages {
		if index >= accepted {
			stopErr = errors.Join(stopErr, stages[index].file.Close())
			continue
		}
		if err := stagefile.BarrierAndClose(stages[index].file, stages[index].dest, injector); err != nil {
			stopErr = err
			accepted = index
		}
	}
	return accepted, stopErr
}

// linkBatchStages links the accepted stages in order and stops at the first
// failure; it returns how many destinations were linked.
func (s *Store) linkBatchStages(accepted []batchStage, injector FaultInjector) (count int, cleanupErr, resultErr error) {
	for linked, staged := range accepted {
		if injector != nil {
			if err := injector.OnLink(staged.stage, staged.dest); err != nil {
				return linked, cleanupErr, err
			}
		}
		closeErr, err := s.link(staged.stage, staged.dest)
		cleanupErr = prooferr.JoinOutcome(cleanupErr, closeErr)
		if err != nil {
			return linked, cleanupErr, err
		}
	}
	return len(accepted), cleanupErr, nil
}

// writeBatchStages creates and fills stages in record order. Cancellation is
// observed only before each stage is created; once created, a stage stays
// owned by the batch. The first failure ends the batch; earlier stages remain
// the accepted prefix. created reports whether any stage name was created,
// including one removed after its failed write, so its removal is barriered.
func (s *Store) writeBatchStages(ctx context.Context, dirPath string, records []independentRecord, injector FaultInjector) (stages []batchStage, created bool, err error) {
	stages = make([]batchStage, 0, len(records))
	for _, record := range records {
		id, idErr := randomid.NewRandomID()
		if idErr != nil {
			return stages, created, idErr
		}
		staged := batchStage{stage: filepath.Join(dirPath, stagename.Name(id)), dest: filepath.Join(dirPath, record.name)}
		staged.file, err = s.openStageContext(ctx, staged.stage, staged.dest, injector)
		if err != nil {
			return stages, created, err
		}
		created = true
		if err = stagefile.Write(staged.file, record.data, staged.dest, injector); err != nil {
			err = errors.Join(err, staged.file.Close())
			return stages, created, errors.Join(err, s.unlinkStage(staged.stage, staged.dest, injector))
		}
		stages = append(stages, staged)
	}
	return stages, created, nil
}

// barrierLinkedBatch makes every link and stage removal of the batch durable
// with one directory barrier. A failed barrier leaves linked records uncertain.
func (s *Store) barrierLinkedBatch(dirPath string, linked []batchStage, injector FaultInjector) error {
	if injector != nil {
		for _, staged := range linked {
			if err := injector.OnPostLinkDirBarrier(staged.dest); err != nil {
				return recordfault.Barrier("", err)
			}
		}
		if len(linked) == 0 {
			if err := injector.OnCleanupDirBarrier(dirPath); err != nil {
				return err
			}
		}
	}
	if err := s.barrierDir(dirPath); err != nil {
		if len(linked) == 0 {
			return err
		}
		return recordfault.Barrier("", err)
	}
	return nil
}

func (td *TaskDir) commitRecord(name string, rec any) error {
	data, err := recordcodec.MarshalControl(rec)
	if err != nil {
		return err
	}
	_, cleanupErr, err := td.store.stageAndCommit(td.Dir, name, data, td.store.faultInjector)
	return errors.Join(err, cleanupErr)
}
