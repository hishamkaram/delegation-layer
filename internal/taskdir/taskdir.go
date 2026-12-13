package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"
)

// TaskDir owns independent lock descriptors. Execution authority is never
// reconstructed from a pathname or transferred to another opened TaskDir.
type TaskDir struct {
	store          *Store
	TaskID         string
	Dir            string
	admissionLock  *LockFile
	runLock        *LockFile
	mu             sync.Mutex
	runnerLease    *RunnerLease
	admissionLease *AdmissionLease
	closed         bool
	// preparedSnapshot is installed only for the duration of one closure
	// candidate read by that read's goroutine; see withPreparedSetSnapshot.
	preparedSnapshot *preparedSetSnapshot
}

// preparedSetSnapshot is one validated observation of the immutable prepared
// records. A closure candidate read validates them once and lets the lifetime
// record validators it runs share that result instead of re-reading them.
type preparedSetSnapshot struct {
	request  task.TaskRecord
	meta     task.MetaRecord
	specHash string
	metaHash string
}

// withPreparedSetSnapshot validates the prepared set once and serves that
// result to every prepared-set read inside operation. The snapshot belongs to
// this call: it is installed only when none is active and removed on return,
// so no observation outlives the read that validated it.
func (td *TaskDir) withPreparedSetSnapshot(ctx context.Context, operation func() error) error {
	if td.preparedSnapshot != nil {
		return operation()
	}
	request, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return err
	}
	td.preparedSnapshot = &preparedSetSnapshot{request: *request, meta: *meta, specHash: specHash, metaHash: metaHash}
	defer func() { td.preparedSnapshot = nil }()
	return operation()
}

func closeTaskQuietly(td *TaskDir) {
	if td != nil {
		if err := td.Close(); err != nil {
			return
		}
	}
}

func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Store) newTaskHandle(id string, createLocks bool) (*TaskDir, error) {
	openLock := s.openExistingLock
	if createLocks {
		openLock = s.openLock
	}
	dir := filepath.Join(s.Root, "tasks", id)
	adm, err := openLock(filepath.Join(dir, ".admission.lock"), LockLevelAdmission)
	if err != nil {
		return nil, err
	}
	run, err := openLock(filepath.Join(dir, ".run.lock"), LockLevelRun)
	if err != nil {
		closeLockQuietly(adm)
		return nil, err
	}
	return &TaskDir{store: s, TaskID: id, Dir: dir, admissionLock: adm, runLock: run}, nil
}

func (s *Store) OpenTask(id string) (*TaskDir, error) {
	if err := task.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.newTaskHandle(id, false)
}

func (td *TaskDir) Close() error {
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.closed {
		return nil
	}
	if td.runnerLease != nil {
		if err := td.runnerLease.Release(); err != nil {
			return err
		}
	}
	if td.admissionLease != nil {
		if err := td.admissionLease.Release(); err != nil {
			return err
		}
	}
	if err := td.runLock.closeIdle(); err != nil {
		return err
	}
	if err := td.admissionLock.closeIdle(); err != nil {
		return err
	}
	td.closed = true
	return nil
}

// RunnerLeaseReleased checks the run lease without waiting. A busy run lease
// means a budget-stop handoff is durable but the runner has not finished
// releasing its execution authority yet.
func (td *TaskDir) RunnerLeaseReleased() (released bool, resultErr error) {
	if td == nil || td.runLock == nil || td.store == nil || td.store.maintLock == nil {
		return false, task.ErrInvalidPermit
	}
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		if errors.Is(err, task.ErrLockBusy) {
			return false, nil
		}
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	if err := td.runLock.LockEXNonblocking(); err != nil {
		if errors.Is(err, task.ErrLockBusy) {
			return false, nil
		}
		return false, err
	}
	if err := td.runLock.Unlock(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) CreateTask(id string, req *task.TaskRecord, brief []byte, meta *task.MetaRecord) (_ *TaskDir, resultErr error) {
	return s.CreateTaskContext(context.Background(), id, req, brief, meta)
}

func (s *Store) CreateTaskContext(ctx context.Context, id string, req *task.TaskRecord, brief []byte, meta *task.MetaRecord) (_ *TaskDir, resultErr error) {
	creationAttempted := false
	defer func() {
		if !creationAttempted && resultErr != nil {
			resultErr = &TaskCreationNotAttemptedError{cause: resultErr}
		}
	}()
	if err := lifetimeContextErr(ctx); err != nil {
		return nil, err
	}
	reqData, metaData, err := s.validateCreateInput(id, req, brief, meta)
	if err != nil {
		return nil, annotateTaskCreationError("validating task creation", err)
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return nil, annotateTaskCreationError("acquiring task mutation ancestors", err)
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	namespace, err := s.acquireCreationNamespaceContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if namespace != nil {
		defer s.finishCreationNamespace(&resultErr, namespace)
	}
	if err = s.requireNamespaceUnrefusedContext(ctx, id); err != nil {
		return nil, err
	}
	if err = s.requireTaskNotRetiredContext(ctx, id); err != nil {
		return nil, err
	}
	contextLease, err := s.retainTaskCreationContext(ctx, req)
	if err != nil {
		return nil, err
	}
	if contextLease != nil {
		defer func() { resultErr = errors.Join(resultErr, contextLease.Close()) }()
	}

	if err = s.requireOriginAdmissionContext(ctx, req.Origin); err != nil {
		return nil, err
	}
	creationAttempted = true
	td, err := s.commitPreparedTaskContext(ctx, id, brief, reqData, metaData)
	if err != nil {
		return nil, err
	}

	if err = s.validateCreatedConnectorContext(ctx, req, contextLease); err != nil {
		return nil, s.closeFailedTaskCreation(td, err, false)
	}

	return td, nil
}

// Keep established error classifications and messages intact while adding a
// fixed stage to otherwise opaque missing-file failures during initialization.
func annotateTaskCreationError(stage string, err error) error {
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fmt.Errorf("%s: %w", stage, err)
}

func (s *Store) validateCreateInput(id string, req *task.TaskRecord, brief []byte, meta *task.MetaRecord) ([]byte, []byte, error) {
	if req == nil || meta == nil {
		return nil, nil, errors.New("nil prepared record")
	}
	if err := NormalizeTaskRecord(s.Root, req); err != nil {
		return nil, nil, err
	}
	if err := task.ValidateTaskID(id); err != nil {
		return nil, nil, err
	}
	if err := task.ValidateTaskRecord(req); err != nil {
		return nil, nil, err
	}
	if !preparedIDsMatch(s.RootID, id, req, meta) {
		return nil, nil, task.ErrIdentityMismatch
	}
	if int64(len(brief)) != req.BriefLength || task.ComputeSHA256(brief) != req.BriefSHA256 {
		return nil, nil, task.ErrIdentityMismatch
	}
	reqData, err := marshalControlRecord(req)
	if err != nil {
		return nil, nil, err
	}
	meta.SpecSHA256 = task.ComputeSHA256(reqData)
	if err = task.ValidateMetaRecord(meta); err != nil {
		return nil, nil, err
	}
	if meta.Predicate.Adapter != req.Provider || meta.Predicate.Mode != req.Mode || !reflect.DeepEqual(meta.RequestedConfig, req.RequestedConfig) {
		return nil, nil, task.ErrIdentityMismatch
	}
	metaData, err := s.marshalPreparedMeta(id, meta)
	if err != nil {
		return nil, nil, err
	}
	return reqData, metaData, nil
}

func (td *TaskDir) prepareSetContext(ctx context.Context, brief, reqData, metaData []byte) error {
	guarded := false
	for _, name := range []string{"submit.json", "provider.start"} {
		found, err := td.store.exists(filepath.Join(td.Dir, name))
		if err != nil {
			return err
		}
		guarded = guarded || found
	}
	records := []struct {
		name   string
		data   []byte
		exists bool
	}{{"brief.md", brief, false}, {"task.json", reqData, false}, {"meta.json", metaData, false}}
	// Validate all available fragments before adding any missing immutable record.
	for index, record := range records {
		exists, err := td.validatePreparedRecord(record.name, record.data, guarded)
		if err != nil {
			return err
		}
		records[index].exists = exists
	}
	missing := make([]independentRecord, 0, len(records))
	for _, record := range records {
		if !record.exists {
			missing = append(missing, independentRecord{name: record.name, data: record.data})
		}
	}
	if len(missing) > 0 {
		// The prepared records are independent immutable fragments: validation
		// above accepts any durable subset, so they share one batch barrier.
		cleanupErr, err := td.store.publishIndependentRecordsContext(ctx, td.Dir, missing)
		if err = errors.Join(err, cleanupErr); err != nil {
			return err
		}
	}
	_, _, _, _, err := td.loadAndValidatePreparedSetContext(ctx)
	return err
}

func (td *TaskDir) validatePreparedRecord(name string, data []byte, guarded bool) (bool, error) {
	limit := int64(task.MaxControlRecordSize)
	if name == "brief.md" {
		limit = task.MaxBriefSize
	}
	existing, err := td.store.readBytes(filepath.Join(td.Dir, name), limit)
	if err == nil {
		matches, e := samePreparedRecord(name, existing, data)
		if e != nil {
			return false, e
		}
		if !matches {
			return false, task.ErrRequestConflict
		}
		return true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if guarded {
		return false, fmt.Errorf("%w: guarded prepared set is incomplete", task.ErrInvariantFault)
	}
	return false, nil
}

func samePreparedRecord(name string, existing, data []byte) (bool, error) {
	if name != "meta.json" {
		return bytes.Equal(existing, data), nil
	}
	var old, proposed task.MetaRecord
	if err := task.DecodeStrict(existing, &old); err != nil {
		return false, err
	}
	if err := task.DecodeStrict(data, &proposed); err != nil {
		return false, err
	}
	if err := task.ValidateMetaRecord(&old); err != nil {
		return false, err
	}
	proposed.CreatedAt = old.CreatedAt
	return reflect.DeepEqual(old, proposed), nil
}

// briefIdentity is the SHA-256 and length of the brief bytes actually read,
// matched against the request's BriefSHA256 and BriefLength.
type briefIdentity struct {
	sha256 string
	length int64
}

// loadAndValidatePreparedSet validates the current prepared set without
// retaining the brief: it streams the brief into its identity first.
func (td *TaskDir) loadAndValidatePreparedSet() (*task.TaskRecord, *task.MetaRecord, string, string, error) {
	digest, length, err := td.store.readDigest(filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, nil, "", "", err
	}
	return td.loadAndValidatePreparedSetWithReader(briefIdentity{sha256: digest, length: length}, td.store.readBytes)
}

func (td *TaskDir) loadAndValidatePreparedSetContext(ctx context.Context) (*task.TaskRecord, *task.MetaRecord, string, string, error) {
	if ctx == nil {
		return nil, nil, "", "", context.Canceled
	}
	if snapshot := td.preparedSnapshot; snapshot != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, "", "", err
		}
		request, meta := snapshot.request, snapshot.meta
		return &request, &meta, snapshot.specHash, snapshot.metaHash, nil
	}
	request, meta, specHash, metaHash, err := td.loadPreparedSetContext(ctx)
	// Local file reads complete synchronously. Recheck after guard validation
	// so a caller deadline can never produce a successful prepared-set proof.
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, nil, "", "", err
	}
	return request, meta, specHash, metaHash, nil
}

func (td *TaskDir) loadPreparedSetContext(ctx context.Context) (*task.TaskRecord, *task.MetaRecord, string, string, error) {
	digest, length, err := td.store.readDigestContext(ctx, filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, nil, "", "", err
	}
	return td.loadAndValidatePreparedSetWithReader(briefIdentity{sha256: digest, length: length}, func(path string, limit int64) ([]byte, error) {
		return td.store.readBytesContext(ctx, path, limit)
	})
}

// loadAndValidatePreparedBrief is the only prepared-set entry that retains
// the brief bytes; it validates them through the same canonical validator.
func (td *TaskDir) loadAndValidatePreparedBrief() ([]byte, error) {
	brief, err := td.store.readBytes(filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, err
	}
	observed := briefIdentity{sha256: task.ComputeSHA256(brief), length: int64(len(brief))}
	if _, _, _, _, err = td.loadAndValidatePreparedSetWithReader(observed, td.store.readBytes); err != nil {
		return nil, err
	}
	return brief, nil
}

// loadAndValidatePreparedSetWithReader is the canonical prepared-set
// validator. Its caller has already read the brief into its identity.
func (td *TaskDir) loadAndValidatePreparedSetWithReader(brief briefIdentity, read func(string, int64) ([]byte, error)) (*task.TaskRecord, *task.MetaRecord, string, string, error) {
	reqBytes, err := read(filepath.Join(td.Dir, "task.json"), task.MaxControlRecordSize)
	if err != nil {
		return nil, nil, "", "", err
	}
	metaBytes, err := read(filepath.Join(td.Dir, "meta.json"), task.MaxControlRecordSize)
	if err != nil {
		return nil, nil, "", "", err
	}
	var meta task.MetaRecord
	req, err := td.decodeTaskRequest(reqBytes)
	if err != nil {
		return nil, nil, "", "", err
	}
	if err = task.DecodeStrict(metaBytes, &meta); err != nil {
		return nil, nil, "", "", err
	}
	if err = task.ValidateMetaRecord(&meta); err != nil {
		return nil, nil, "", "", err
	}
	specHash := task.ComputeSHA256(reqBytes)
	metaHash := task.ComputeSHA256(metaBytes)
	if err = td.matchPrepared(&req, &meta, brief, specHash); err != nil {
		return nil, nil, "", "", err
	}
	if err = td.validateGuards(&req, &meta, specHash, metaHash); err != nil {
		return nil, nil, "", "", err
	}
	return &req, &meta, specHash, metaHash, nil
}

func (td *TaskDir) matchPrepared(req *task.TaskRecord, meta *task.MetaRecord, brief briefIdentity, spec string) error {
	if req.RootID != td.store.RootID || req.TaskID != td.TaskID || meta.RootID != td.store.RootID || meta.TaskID != td.TaskID || meta.SpecSHA256 != spec {
		return task.ErrIdentityMismatch
	}
	if req.BriefSHA256 != brief.sha256 || req.BriefLength != brief.length {
		return task.ErrIdentityMismatch
	}
	if meta.Predicate.Adapter != req.Provider || meta.Predicate.Mode != req.Mode || !reflect.DeepEqual(req.RequestedConfig, meta.RequestedConfig) {
		return task.ErrIdentityMismatch
	}
	return nil
}

func (td *TaskDir) validateGuards(req *task.TaskRecord, meta *task.MetaRecord, specHash, metaHash string) error {
	if err := td.validateSubmitGuard(meta, specHash, metaHash); err != nil {
		return err
	}
	return td.validateStartGuard(req, specHash, metaHash)
}

func (td *TaskDir) validateSubmitGuard(meta *task.MetaRecord, specHash, metaHash string) error {
	var submit task.SubmitRecord
	if err := td.store.readRecord(filepath.Join(td.Dir, "submit.json"), &submit); err == nil {
		if err = task.ValidateSubmitRecord(&submit); err != nil {
			return err
		}
		if submit.RootID != td.store.RootID || submit.TaskID != td.TaskID || submit.SpecSHA256 != specHash || submit.MetaSHA256 != metaHash || !reflect.DeepEqual(submit.Supervisor, meta.SupervisorConfig) {
			return task.ErrIdentityMismatch
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (td *TaskDir) validateStartGuard(req *task.TaskRecord, specHash, metaHash string) error {
	var start task.ProviderStartRecord
	if err := td.store.readRecord(filepath.Join(td.Dir, "provider.start"), &start); err == nil {
		if err = task.ValidateProviderStartRecord(&start); err != nil {
			return err
		}
		requestedBudget, budgetErr := req.ExecutionBudget()
		startBudget, startErr := start.ExecutionBudget()
		if budgetErr != nil || startErr != nil {
			return errors.Join(budgetErr, startErr)
		}
		if requestedBudget != startBudget {
			return task.ErrIdentityMismatch
		}
		if start.RootID != td.store.RootID || start.TaskID != td.TaskID || start.SpecSHA256 != specHash || start.MetaSHA256 != metaHash || start.BudgetNanos != req.BudgetNanos {
			return task.ErrIdentityMismatch
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// PreparedRecords returns the complete validated immutable request and binding.
func (td *TaskDir) PreparedRecords() (*task.TaskRecord, *task.MetaRecord, error) {
	req, meta, _, _, err := td.loadAndValidatePreparedSet()
	return req, meta, err
}

func (td *TaskDir) PrepareSubmission(supervisor task.SupervisorRef) (_ *SubmissionPermit, resultErr error) {
	return td.PrepareSubmissionContext(context.Background(), supervisor)
}

func (td *TaskDir) PrepareSubmissionContext(ctx context.Context, supervisor task.SupervisorRef) (_ *SubmissionPermit, resultErr error) {
	if err := lifetimeContextErr(ctx); err != nil {
		return nil, err
	}
	if err := td.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, err
	}
	if err := td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, td.store.maintLock.Unlock())
	}
	success := false
	defer func() {
		if !success {
			resultErr = errors.Join(resultErr, td.admissionLock.Unlock(), td.store.maintLock.Unlock())
		}
	}()
	req, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(supervisor, meta.SupervisorConfig) {
		return nil, task.ErrIdentityMismatch
	}
	exists, err := td.store.exists(filepath.Join(td.Dir, "submit.json"))
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, task.ErrAlreadySubmitted
	}
	if err = td.requireTaskLaunchPermissionContext(ctx); err != nil {
		return nil, err
	}
	if err = td.validateExecutionDirectories(ctx, req); err != nil {
		return nil, err
	}
	rec := task.SubmitRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: specHash, MetaSHA256: metaHash, Label: fmt.Sprintf("delegate:%s:%s", td.store.RootID, td.TaskID), Supervisor: supervisor, CreatedAt: timestamp()}
	if err = task.ValidateSubmitRecord(&rec); err != nil {
		return nil, err
	}
	data, marshalErr := marshalControlRecord(rec)
	if marshalErr != nil {
		return nil, marshalErr
	}
	_, cleanupErr, commitErr := td.store.stageReaderContext(ctx, td.Dir, "submit.json", bytes.NewReader(data), td.store.faultInjector)
	if err = errors.Join(commitErr, cleanupErr); err != nil {
		return nil, err
	}
	lease := newAdmissionLease(td.admissionLock, td.store.maintLock)
	td.mu.Lock()
	td.admissionLease = lease
	td.mu.Unlock()
	success = true
	return newSubmissionPermit(td.TaskID, lease, rec), nil
}

func (td *TaskDir) commitRecord(name string, rec any) error {
	data, err := marshalControlRecord(rec)
	if err != nil {
		return err
	}
	_, cleanupErr, err := td.store.stageAndCommit(td.Dir, name, data, td.store.faultInjector)
	return errors.Join(err, cleanupErr)
}

func (td *TaskDir) PrepareStart(budget int64) (_ *StartPermit, resultErr error) {
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		return nil, err
	}
	if err := td.runLock.LockEXNonblocking(); err != nil {
		return nil, errors.Join(err, td.store.maintLock.Unlock())
	}
	var project *ConnectorContextLease
	success := false
	defer func() {
		if !success {
			resultErr = errors.Join(resultErr, td.releaseStartPreparation(project))
		}
	}()
	req, _, specHash, metaHash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, err
	}
	if budget == 0 {
		budget = req.BudgetNanos
	}
	if budget != req.BudgetNanos {
		return nil, task.ErrRequestConflict
	}
	if err = td.requireNotAlreadyStarted(); err != nil {
		return nil, err
	}
	project, err = td.store.retainTaskCreationContext(context.Background(), req)
	if err != nil {
		return nil, err
	}
	if err = td.requireTaskLaunchPermissionContext(context.Background()); err != nil {
		return nil, err
	}
	if err = td.validateExecutionDirectories(context.Background(), req); err != nil {
		return nil, err
	}
	if err = td.initializeRaw(); err != nil {
		return nil, err
	}
	executionBudget, err := req.ExecutionBudget()
	if err != nil {
		return nil, err
	}
	rec := task.ProviderStartRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: specHash, MetaSHA256: metaHash, BudgetNanos: budget, BudgetUnlimited: executionBudget.Unlimited(), CreatedAt: timestamp()}
	if err = task.ValidateProviderStartRecord(&rec); err != nil {
		return nil, err
	}
	if err = td.commitRecord("provider.start", rec); err != nil {
		return nil, err
	}
	lease := newRunnerLease(td.runLock, td.store.maintLock, filepath.Join(td.Dir, "raw"))
	lease.state.project = project
	td.mu.Lock()
	td.runnerLease = lease
	td.mu.Unlock()
	success = true
	return newStartPermit(td.TaskID, lease, rec), nil
}

func (td *TaskDir) requireNotAlreadyStarted() error {
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json"} {
		exists, err := td.store.exists(filepath.Join(td.Dir, name))
		if err != nil {
			return err
		}
		if exists {
			return task.ErrAlreadyStarted
		}
	}
	return nil
}

func (td *TaskDir) releaseStartPreparation(project *ConnectorContextLease) error {
	lockErr := errors.Join(td.runLock.Unlock(), td.store.maintLock.Unlock())
	if project != nil {
		return errors.Join(lockErr, project.Close())
	}
	return lockErr
}

func (td *TaskDir) initializeRaw() error {
	dir := filepath.Join(td.Dir, "raw")
	if err := td.store.mkdir(dir, td.store.faultInjector); err != nil {
		return err
	}
	for _, name := range []string{"stdout", "stderr"} {
		f, err := td.store.openFile(filepath.Join(dir, name), unix.O_CREAT|unix.O_RDWR)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			closeFileQuietly(f)
			return err
		}
		if info.Size() != 0 {
			closeFileQuietly(f)
			return fmt.Errorf("%w: unexplained pre-start raw bytes", task.ErrEvidenceFault)
		}
		if err = errors.Join(platformBarrierFile(f), f.Close()); err != nil {
			return err
		}
	}
	return td.store.barrierDir(dir)
}

func preparedIDsMatch(root, id string, req *task.TaskRecord, meta *task.MetaRecord) bool {
	return req.RootID == root && req.TaskID == id && meta.RootID == root && meta.TaskID == id
}

func (s *Store) allowInitialLocks(dir string) (bool, error) {
	for _, name := range []string{"brief.md", "task.json", "meta.json", "submit.json", "provider.start"} {
		exists, err := s.entryExists(filepath.Join(dir, name))
		if err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	return true, nil
}

// Caller retains maintenance, mutation and opted-in namespace ownership.
func (s *Store) commitPreparedTaskContext(ctx context.Context, id string, brief, reqData, metaData []byte) (*TaskDir, error) {
	dir := filepath.Join(s.Root, "tasks", id)

	if err := s.mkdirTaskDirectoryContext(ctx, dir, s.faultInjector); err != nil {
		return nil, annotateTaskCreationError("creating task directory", err)
	}
	createLocks, err := s.allowInitialLocks(dir)
	if err != nil {
		return nil, annotateTaskCreationError("checking initial task locks", err)
	}
	td, err := s.newTaskHandle(id, createLocks)
	if err != nil {
		return nil, annotateTaskCreationError(fmt.Sprintf("opening task locks (create=%t)", createLocks), err)
	}
	if err = td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		return nil, s.closeFailedTaskCreation(td, annotateTaskCreationError("acquiring task admission", err), false)
	}
	err = td.prepareSetContext(ctx, brief, reqData, metaData)
	unlockErr := td.admissionLock.Unlock()
	if unlockErr != nil {
		return nil, s.closeFailedTaskCreation(td, annotateTaskCreationError("preparing task records", errors.Join(err, unlockErr)), true)
	}
	if err != nil {
		return nil, s.closeFailedTaskCreation(td, annotateTaskCreationError("preparing task records", err), false)
	}
	return td, nil
}
