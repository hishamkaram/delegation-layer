package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

// BarrierFile flushes an open file to stable storage using this platform's
// required durability barrier.
func BarrierFile(file *os.File) error {
	return platformBarrierFile(file)
}

func closeFileQuietly(f *os.File) {
	if err := f.Close(); err != nil {
		return
	}
}

func platformBarrierDir(dirPath string) error {
	dir, err := os.Open(dirPath)
	if err != nil {
		return fmt.Errorf("opening dir for barrier %s: %w", dirPath, err)
	}
	defer closeFileQuietly(dir)
	return platformBarrierFile(dir)
}

func findDirectoriesToCreate(cleanTarget string) ([]string, error) {
	var toCreate []string
	cur := cleanTarget
	for {
		lInfo, statErr := os.Lstat(cur)
		if statErr == nil {
			if lInfo.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("ancestor %s is a symlink", cur)
			}
			break
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("stat %s: %w", cur, statErr)
		}
		toCreate = append([]string{cur}, toCreate...)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return toCreate, nil
}

func barrierDirAndParent(dir string, injector FaultInjector) error {
	if injector != nil {
		if bErr := injector.OnDirBarrier(dir); bErr != nil {
			return fmt.Errorf("injected dir barrier error: %w", bErr)
		}
	}
	if err := platformBarrierDir(dir); err != nil {
		return fmt.Errorf("barrying newly created dir %s: %w", dir, err)
	}
	parent := filepath.Dir(dir)
	if injector != nil {
		if pbErr := injector.OnParentDirBarrier(parent); pbErr != nil {
			return fmt.Errorf("injected parent dir barrier error: %w", pbErr)
		}
	}
	if err := platformBarrierDir(parent); err != nil {
		return fmt.Errorf("barrying parent dir %s: %w", parent, err)
	}
	return nil
}

func createDirectoriesWithAncestorBarrier(targetDir string, injector FaultInjector) error {
	return createDirectoriesWithAncestorBarrierContext(context.Background(), targetDir, injector)
}

func createDirectoriesWithAncestorBarrierContext(ctx context.Context, targetDir string, injector FaultInjector) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanTarget := filepath.Clean(targetDir)
	info, err := os.Lstat(cleanTarget)
	if err == nil {
		return validateExistingDirectory(cleanTarget, info, injector)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	toCreate, fErr := findDirectoriesToCreate(cleanTarget)
	if fErr != nil {
		return fErr
	}
	return createMissingDirectoriesContext(ctx, toCreate, injector)
}

func validateExistingDirectory(path string, info os.FileInfo, injector FaultInjector) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	return barrierDirAndParent(path, injector)
}

func createMissingDirectoriesContext(ctx context.Context, toCreate []string, injector FaultInjector) error {
	// The first existing ancestor may have been created by an earlier failed
	// attempt. Repair its own parent entry before relying on new descendants.
	if len(toCreate) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := barrierDirAndParent(filepath.Dir(toCreate[0]), injector); err != nil {
			return err
		}
	}
	for _, dir := range toCreate {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("creating directory %s: %w", dir, err)
		}
		if err := barrierDirAndParent(dir, injector); err != nil {
			return err
		}
	}
	return nil
}

func writeStageContent(f *os.File, data []byte, destPath string, injector FaultInjector) error {
	toWrite := data
	if injector != nil {
		n, wErr := injector.OnStageWrite(destPath, data)
		if wErr != nil {
			return fmt.Errorf("injected stage write error: %w", wErr)
		}
		if n < 0 || n > len(data) {
			return errors.New("invalid injected write count")
		}
		if n < len(data) {
			toWrite = data[:n]
		}
	}
	n, wErr := f.Write(toWrite)
	if wErr != nil {
		return fmt.Errorf("writing stage file: %w", wErr)
	}
	if n < len(data) {
		return errors.New("short write on stage file")
	}
	return nil
}

func barrierAndCloseStage(f *os.File, destPath string, injector FaultInjector) error {
	if injector != nil {
		if bErr := injector.OnStageBarrier(destPath); bErr != nil {
			return fmt.Errorf("injected stage barrier error: %w", bErr)
		}
	}
	if bErr := platformBarrierFile(f); bErr != nil {
		return fmt.Errorf("barrying stage file: %w", bErr)
	}

	if injector != nil {
		if cErr := injector.OnStageClose(destPath); cErr != nil {
			return fmt.Errorf("injected stage close error: %w", cErr)
		}
	}
	if cErr := f.Close(); cErr != nil {
		return fmt.Errorf("closing stage file: %w", cErr)
	}
	return nil
}

// stageAndCommit stages bytes using create-once publication. Callers enforce
// record-specific limits; control records use marshalControlRecord.
func (s *Store) stageAndCommit(dirPath, filename string, data []byte, injector FaultInjector) (bool, error, error) {
	return s.stageReader(dirPath, filename, bytes.NewReader(data), injector)
}

func (s *Store) stageReader(dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	return s.stageReaderContext(context.Background(), dirPath, filename, reader, injector)
}

func (s *Store) stageReaderContext(ctx context.Context, dirPath, filename string, reader io.Reader, injector FaultInjector) (committed bool, cleanupErr, resultErr error) {
	ctx, cancel, err := persistenceContext(ctx)
	if err != nil {
		return false, nil, err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return false, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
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
	defer closeFileQuietly(dir)
	id, err := randomid.NewRandomID()
	if err != nil {
		return false, nil, err
	}
	stage := filepath.Join(dirPath, "stage."+id+".tmp")
	dest := filepath.Join(dirPath, filename)
	f, err := s.openStageContext(ctx, stage, dest, injector)
	if err != nil {
		return false, nil, err
	}
	if err = writeStageReader(f, reader, dest, injector); err != nil {
		err = errors.Join(err, f.Close())
		return false, s.removeFailedStage(removeFailedStage, stage, dest, injector), err
	}
	if err = barrierAndCloseStage(f, dest, injector); err != nil {
		err = errors.Join(err, f.Close())
		return false, s.removeFailedStage(removeFailedStage, stage, dest, injector), err
	}
	committed, linked, cleanupErr, resultErr := s.commitStage(stage, dest, injector)
	if linked {
		// commitStage already removed this attempt's stage, or reported why
		// it could not, before the barrier that covers both names.
		return committed, cleanupErr, resultErr
	}
	if !errors.Is(resultErr, os.ErrExist) {
		cleanupErr = errors.Join(cleanupErr, s.removeFailedStage(removeFailedStage, stage, dest, injector))
	}
	if errors.Is(resultErr, os.ErrExist) {
		// stageReader owns this newly created stage. A competing publisher
		// owns dest, so clean only this attempt's stage before returning the
		// publication race to the caller for winner verification.
		cleanupErr = errors.Join(cleanupErr, s.cleanupStage(stage, dest, injector))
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
	return s.openFile(stage, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY)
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
	if err := s.link(stage, dest); err != nil {
		return false, false, nil, err
	}
	cleanupErr = s.unlinkStage(stage, dest, injector)
	if injector != nil {
		if err := injector.OnPostLinkDirBarrier(dest); err != nil {
			return false, true, cleanupErr, fmt.Errorf("%w: %w", task.ErrUncertainDurability, err)
		}
	}
	if err := s.barrierDir(dirPath); err != nil {
		return false, true, cleanupErr, fmt.Errorf("%w: %w", task.ErrUncertainDurability, err)
	}
	if injector != nil {
		if err := injector.OnAfterLinkDirBarrier(dest); err != nil {
			return true, true, errors.Join(cleanupErr, err), nil
		}
	}
	return true, true, cleanupErr, nil
}

func writeStageReader(f *os.File, r io.Reader, dest string, inj FaultInjector) error {
	buffer := make([]byte, 32*1024)
	for {
		n, err := r.Read(buffer)
		if n > 0 {
			if e := writeStageContent(f, buffer[:n], dest, inj); e != nil {
				return e
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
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
	unlinkErr := s.unlinkStage(stage, dest, inj)
	dir := filepath.Dir(stage)
	if inj != nil {
		if err := inj.OnCleanupDirBarrier(dir); err != nil {
			return errors.Join(unlinkErr, err)
		}
	}
	return errors.Join(unlinkErr, s.barrierDir(dir))
}

// unlinkStage removes only this attempt's stage name. The caller owns the
// directory barrier that makes the removal durable.
func (s *Store) unlinkStage(stage, dest string, inj FaultInjector) error {
	if observer, ok := inj.(CleanupDestinationInjector); ok {
		if err := observer.OnCleanupDestination(dest, stage); err != nil {
			return err
		}
	}
	if inj != nil {
		if err := inj.OnCleanupUnlink(stage); err != nil {
			return err
		}
	}
	return s.unlink(stage)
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
	ctx, cancel, err := persistenceContext(ctx)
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
	defer closeFileQuietly(dir)
	stages, created, stopErr := s.writeBatchStages(ctx, dirPath, records, injector)
	accepted, err := barrierBatchStages(stages, injector)
	stopErr = errors.Join(stopErr, err)
	linked, err := s.linkBatchStages(stages[:accepted], injector)
	stopErr = errors.Join(stopErr, err)
	for _, staged := range stages {
		cleanupErr = errors.Join(cleanupErr, s.unlinkStage(staged.stage, staged.dest, injector))
	}
	if !created {
		return cleanupErr, stopErr
	}
	if barrierErr := s.barrierLinkedBatch(dirPath, stages[:linked], injector); barrierErr != nil {
		return cleanupErr, errors.Join(stopErr, barrierErr)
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
		if err := barrierAndCloseStage(stages[index].file, stages[index].dest, injector); err != nil {
			stopErr = errors.Join(err, stages[index].file.Close())
			accepted = index
		}
	}
	return accepted, stopErr
}

// linkBatchStages links the accepted stages in order and stops at the first
// failure; it returns how many destinations were linked.
func (s *Store) linkBatchStages(accepted []batchStage, injector FaultInjector) (int, error) {
	for linked, staged := range accepted {
		if injector != nil {
			if err := injector.OnLink(staged.stage, staged.dest); err != nil {
				return linked, err
			}
		}
		if err := s.link(staged.stage, staged.dest); err != nil {
			return linked, err
		}
	}
	return len(accepted), nil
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
		staged := batchStage{stage: filepath.Join(dirPath, "stage."+id+".tmp"), dest: filepath.Join(dirPath, record.name)}
		staged.file, err = s.openStageContext(ctx, staged.stage, staged.dest, injector)
		if err != nil {
			return stages, created, err
		}
		created = true
		if err = writeStageContent(staged.file, record.data, staged.dest, injector); err != nil {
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
				return fmt.Errorf("%w: %w", task.ErrUncertainDurability, err)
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
		return fmt.Errorf("%w: %w", task.ErrUncertainDurability, err)
	}
	return nil
}
