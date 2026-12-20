package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/creationstage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskinput"
)

// TaskCreationNotAttemptedError describes THIS call's pre-commit phase only.
// It says nothing about another invocation's task existence or submission.
type TaskCreationNotAttemptedError struct{ cause error }

func (e *TaskCreationNotAttemptedError) Error() string { return e.cause.Error() }
func (e *TaskCreationNotAttemptedError) Unwrap() error { return e.cause }
func CreationNotAttempted(err error) bool {
	var phase *TaskCreationNotAttemptedError
	return errors.As(err, &phase)
}

func (s *Store) CreateTask(id string, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) (_ *TaskDir, resultErr error) {
	return s.CreateTaskContext(context.Background(), id, req, brief, meta)
}

func (s *Store) CreateTaskContext(ctx context.Context, id string, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) (_ *TaskDir, resultErr error) {
	creationAttempted := false
	defer func() {
		if !creationAttempted && resultErr != nil {
			resultErr = &TaskCreationNotAttemptedError{cause: resultErr}
		}
	}()
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	reqData, metaData, err := s.validateCreateInput(id, req, brief, meta)
	if err != nil {
		return nil, creationstage.Annotate("validating task creation", err)
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return nil, creationstage.Annotate("acquiring task mutation ancestors", err)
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
	if err = s.proveTaskNotRetiredContext(ctx, id); err != nil {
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

func (s *Store) validateCreateInput(id string, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) ([]byte, []byte, error) {
	if req == nil || meta == nil {
		return nil, nil, errors.New("nil prepared record")
	}
	if err := taskinput.NormalizeTaskRecord(s.Root, req); err != nil {
		return nil, nil, err
	}
	reqData, err := prepared.Candidate(s.RootID, id, req, brief, meta)
	if err != nil {
		return nil, nil, err
	}
	metaData, err := s.marshalPreparedMeta(id, meta)
	if err != nil {
		return nil, nil, err
	}
	return reqData, metaData, nil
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
		return nil, creationstage.Annotate("creating task directory", err)
	}
	createLocks, err := s.allowInitialLocks(dir)
	if err != nil {
		return nil, creationstage.Annotate("checking initial task locks", err)
	}
	td, err := s.newTaskHandle(id, createLocks)
	if err != nil {
		return nil, creationstage.Annotate(fmt.Sprintf("opening task locks (create=%t)", createLocks), err)
	}
	if err = td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		return nil, s.closeFailedTaskCreation(td, creationstage.Annotate("acquiring task admission", err), false)
	}
	err = td.prepareSetContext(ctx, brief, reqData, metaData)
	unlockErr := td.admissionLock.Unlock()
	if unlockErr != nil {
		return nil, s.closeFailedTaskCreation(td, creationstage.Annotate("preparing task records", errors.Join(err, unlockErr)), true)
	}
	if err != nil {
		return nil, s.closeFailedTaskCreation(td, creationstage.Annotate("preparing task records", err), false)
	}
	return td, nil
}

func (s *Store) acquireCreationNamespaceContext(ctx context.Context, id string) (*filelease.LockFile, error) {
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return nil, err
	}
	// Retention retires an ID under its per-ID namespace lease, so creation
	// takes that lease whenever retention is active, as well as for connectors.
	if !slices.Contains(record.RequiredFeatures, rootfeature.NamespaceAdmissionFeature) && !slices.Contains(record.RequiredFeatures, rootfeature.TaskRetentionFeature) {
		return nil, nil
	}
	return s.taskNamespaceContext(ctx, id)
}

func (s *Store) retainTaskCreationContext(ctx context.Context, req *taskspec.TaskRecord) (*ConnectorContextLease, error) {
	if err := s.ValidateNewRequestContext(ctx, *req); err != nil {
		return nil, err
	}
	if req.ConnectorContext == nil {
		return nil, nil
	}
	token, err := projecttoken.Encode(req.ConnectorContext.Project)
	if err != nil {
		return nil, err
	}
	if req.ConnectorContext.DevicePath != nil {
		return s.RetainDevicePathConnectorContext(ctx, req.ConnectorContext.RootToken, token)
	}
	return s.retainConnectorContext(ctx, req.ConnectorContext.RootToken, token, req.ConnectorContext.WorkspaceConstraint)
}

func (s *Store) validateCreatedConnectorContext(ctx context.Context, req *taskspec.TaskRecord, lease *ConnectorContextLease) error {
	if err := s.validateConnectorRecordContext(ctx, req); err != nil {
		return err
	}
	if lease != nil {
		return lease.Validate(ctx)
	}
	return nil
}

func (s *Store) closeFailedTaskCreation(td *TaskDir, cause error, admissionHeld bool) error {
	if !admissionHeld {
		if err := td.Close(); err == nil {
			return cause
		} else {
			cause = errors.Join(cause, err)
		}
	}
	return &ConnectorTaskCleanupError{store: s, task: td, admissionHeld: admissionHeld, ancestors: &connectorAncestors{store: s}, cause: cause}
}
