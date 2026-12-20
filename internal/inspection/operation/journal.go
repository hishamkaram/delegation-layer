package operation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/admissionread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/claimrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/requestrecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/controlwrite"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/permit"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Operation owns one task-bound inspection journal and its immutable request.
// Its control directory is always outside ordinary task records.
type Operation struct {
	store    *taskdir.Store
	control  *taskdir.ControlDir
	request  contract.RequestRecord
	digest   string
	deadline time.Time
	// reading is what this handle's read methods do with the records they
	// return. The zero value proves them, so a caller may act on them; a
	// report handle observes and refuses the write methods.
	reading taskdir.ControlReading
}

// LoadOperation opens existing evidence without creating a journal or renewing
// its deadline. Worker startup and ordinary-task replay use this read path.
func LoadOperation(store *taskdir.Store, taskID string) (operation *Operation, resultErr error) {
	return LoadOperationContext(context.Background(), store, taskID)
}

// LoadOperationContext opens existing evidence while honoring the caller's
// deadline for the rooted maintenance acquisition and bounded record read.
// It never creates a journal or renews its persisted deadline.
func LoadOperationContext(ctx context.Context, store *taskdir.Store, taskID string) (operation *Operation, resultErr error) {
	return loadOperation(ctx, store, taskID, taskdir.ProveControlReads)
}

func loadOperation(ctx context.Context, store *taskdir.Store, taskID string, reading taskdir.ControlReading) (operation *Operation, resultErr error) {
	if store == nil {
		return nil, task.ErrEvidenceFault
	}
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	control, err := store.OpenInspectionContext(ctx, taskID, false)
	if err != nil {
		return nil, err
	}
	defer func() {
		if operation == nil {
			resultErr = errors.Join(resultErr, control.Close())
		}
	}()
	read := func(fn func(*taskdir.ControlTransaction) error) error { return control.ReadWithLock(ctx, reading, fn) }
	loaded, err := taskdir.ControlValue(read, func(tx *taskdir.ControlTransaction) (operationRequest, error) {
		return operationRequestOf(readOperationRequestTx(ctx, tx, store, taskID))
	})
	if err != nil {
		return nil, err
	}
	return &Operation{store: store, control: control, request: contract.CloneRequestRecord(loaded.record), digest: loaded.digest, deadline: loaded.deadline, reading: reading}, nil
}

// operationRequest is one operation's validated request with its digest and
// deadline, decided inside a transaction and returned only once it is proven.
type operationRequest struct {
	record   contract.RequestRecord
	digest   string
	deadline time.Time
}

func operationRequestOf(record contract.RequestRecord, digest string, deadline time.Time, err error) (operationRequest, error) {
	if err != nil {
		return operationRequest{}, err
	}
	return operationRequest{record: record, digest: digest, deadline: deadline}, nil
}

// read runs one of o's read methods under o's reading: a report handle
// observes, any other handle proves what it read before returning.
func (o *Operation) read(ctx context.Context, fn func(*taskdir.ControlTransaction) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.control.ReadWithLock(ctx, o.reading, fn)
}

// reader is o.read bound to ctx, the transaction runner of taskdir.ControlValue.
func (o *Operation) reader(ctx context.Context) func(func(*taskdir.ControlTransaction) error) error {
	return func(fn func(*taskdir.ControlTransaction) error) error { return o.read(ctx, fn) }
}

// tryReader is the nonblocking read of o's control journal in o's reading,
// bound to ctx: the transaction runner of taskdir.ControlValue.
func (o *Operation) tryReader(ctx context.Context) func(func(*taskdir.ControlTransaction) error) error {
	return func(fn func(*taskdir.ControlTransaction) error) error { return o.control.TryRead(ctx, o.reading, fn) }
}

// write runs one of o's record writers. A report handle refuses it.
func (o *Operation) write(ctx context.Context, fn func(*taskdir.ControlTransaction) error) error {
	if err := o.requireActing(); err != nil {
		return err
	}
	return controlwrite.Run(ctx, o.control, fn)
}

// writeOverReceipt runs a writer that derives its record from the receipt:
// one transaction reads the receipt and proves it before any derived write.
func (o *Operation) writeOverReceipt(ctx context.Context, fn func(*taskdir.ControlTransaction, contract.ReceiptRecord) error) error {
	return o.write(ctx, func(tx *taskdir.ControlTransaction) error {
		receipt, err := receiptread.Read(tx, o.digest)
		if err != nil {
			return err
		}
		return fn(tx, receipt)
	})
}

func readOperationRequestTx(ctx context.Context, tx *taskdir.ControlTransaction, store *taskdir.Store, taskID string) (contract.RequestRecord, string, time.Time, error) {
	var request contract.RequestRecord
	if err := tx.Read(recordname.Request, &request); err != nil {
		return request, "", time.Time{}, err
	}
	if err := ctx.Err(); err != nil {
		// Cancellation decides nothing about the request just read; it
		// survives a failed proof of that read.
		return request, "", time.Time{}, tx.Independent(err)
	}
	deadline, err := contract.RequestDeadline(request, store.RootID)
	if err != nil || request.IdentityID() != taskID {
		return request, "", time.Time{}, tx.Refuse(task.ErrEvidenceFault)
	}
	if err = requestrecord.ValidateGroup(store.Root, request); err != nil {
		return request, "", time.Time{}, err
	}
	if err = verifyCanonicalRequest(tx, request); err != nil {
		return request, "", time.Time{}, err
	}
	return request, contract.RequestDigest(request), deadline, nil
}

// OpenOperation opens or creates the inspection journal for request. Static
// validation occurs before any journal directory is created. A replay reads
// request.json under the operation lock before constructing any new deadline.
func OpenOperation(store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, now time.Time) (*Operation, error) {
	return OpenOperationContext(context.Background(), store, request, binding, now)
}

// OpenOperationContext opens or creates an inspection journal while preserving
// the caller's finite setup lifetime.
func OpenOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, now time.Time) (*Operation, error) {
	return openOperationContext(ctx, store, request, binding, now, contract.GroupForRoot(request.RootID), "")
}

// OpenOperationWithIdentityContext gives an admission attempt its own journal
// without changing the normalized logical task or an earlier attempt.
func OpenOperationWithIdentityContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, operationID string, now time.Time) (*Operation, error) {
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return nil, err
	}
	return openOperationContext(ctx, store, request, binding, now, contract.GroupForRoot(request.RootID), operationID)
}

// OpenConcurrentOperation opens a runtime capability inspection in the private
// supervisor's ordinary default group. Saved requests keep their group and
// deadline; this entrypoint never migrates a historical inspection journal.
func OpenConcurrentOperation(store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, now time.Time) (*Operation, error) {
	return OpenConcurrentOperationContext(context.Background(), store, request, binding, now)
}

// OpenConcurrentOperationContext opens or creates a concurrent inspection
// journal while preserving the caller's finite setup lifetime.
func OpenConcurrentOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, now time.Time) (*Operation, error) {
	return openOperationContext(ctx, store, request, binding, now, "default", "")
}

func OpenConcurrentOperationWithIdentityContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, operationID string, now time.Time) (*Operation, error) {
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return nil, err
	}
	return openOperationContext(ctx, store, request, binding, now, "default", operationID)
}

func openOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding contract.Binding, now time.Time, group, operationID string) (operation *Operation, resultErr error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errors.New("nil inspection store")
	}
	if err := requestrecord.ValidateFresh(store.RootID, &request); err != nil {
		return nil, err
	}
	if err := store.ValidateNewRequestContext(ctx, request); err != nil {
		return nil, err
	}
	if err := contract.ValidateBinding(binding); err != nil {
		return nil, err
	}
	expected, err := requestrecord.New(request, binding, group, operationID)
	if err != nil {
		return nil, err
	}
	if err = requestrecord.ValidateGroup(store.Root, expected); err != nil {
		return nil, err
	}
	control, err := store.OpenInspectionContext(ctx, expected.IdentityID(), true)
	if err != nil {
		return nil, err
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			resultErr = errors.Join(resultErr, control.Close())
		}
	}()

	record, digest, deadline, err := establishRequestContext(ctx, control, store.RootID, expected, now)
	if err != nil {
		return nil, err
	}
	op := &Operation{store: store, control: control, request: contract.CloneRequestRecord(record), digest: digest, deadline: deadline}
	closeOnError = false
	return op, nil
}

func establishRequestContext(ctx context.Context, control *taskdir.ControlDir, rootID string, expected contract.RequestRecord, now time.Time) (contract.RequestRecord, string, time.Time, error) {
	established, err := taskdir.ControlValue(controlwrite.Bind(ctx, control), func(tx *taskdir.ControlTransaction) (operationRequest, error) {
		var existing contract.RequestRecord
		readErr := tx.Read(recordname.Request, &existing)
		if readErr == nil {
			return operationRequestOf(acceptExistingRequest(tx, existing, rootID, expected))
		}
		if !task.RecordAbsent(readErr) {
			return operationRequest{}, readErr
		}
		return createRequest(tx, rootID, expected, now)
	})
	return established.record, established.digest, established.deadline, err
}

func acceptExistingRequest(tx *taskdir.ControlTransaction, existing contract.RequestRecord, rootID string, expected contract.RequestRecord) (contract.RequestRecord, string, time.Time, error) {
	deadline, validateErr := contract.RequestDeadline(existing, rootID)
	if validateErr != nil {
		return contract.RequestRecord{}, "", time.Time{}, tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid inspection request: %w", validateErr)))
	}
	if !requestrecord.Same(existing, expected) {
		return contract.RequestRecord{}, "", time.Time{}, tx.Refuse(fmt.Errorf("%w: inspection request or binding changed", task.ErrEvidenceFault))
	}
	// Verify performs the rooted byte-for-byte winner check. Semantic equality is
	// insufficient here: whitespace, field order, or another encoding change
	// would otherwise be accepted while requestDigest silently canonicalized it.
	canonical := expected
	canonical.CreatedAt = existing.CreatedAt
	canonical.Deadline = existing.Deadline
	if err := verifyCanonicalRequest(tx, canonical); err != nil {
		return contract.RequestRecord{}, "", time.Time{}, err
	}
	return existing, contract.RequestDigest(existing), deadline, nil
}

func verifyCanonicalRequest(tx *taskdir.ControlTransaction, request contract.RequestRecord) error {
	return tx.Verify(recordname.Request, request)
}

func createRequest(tx *taskdir.ControlTransaction, rootID string, expected contract.RequestRecord, now time.Time) (operationRequest, error) {
	if now.IsZero() {
		return operationRequest{}, contract.ErrInvalidAdmissionTime
	}
	created := now.UTC()
	candidate := expected
	candidate.CreatedAt = created.Format(time.RFC3339Nano)
	candidate.Deadline = created.Add(contract.InspectionTimeout(candidate.Binding)).Format(time.RFC3339Nano)
	createdRecord, putErr := tx.Put(recordname.Request, candidate)
	if putErr != nil {
		return operationRequest{}, putErr
	}
	if !createdRecord {
		var winner contract.RequestRecord
		if winnerReadErr := tx.Read(recordname.Request, &winner); winnerReadErr != nil {
			return operationRequest{}, winnerReadErr
		}
		return operationRequestOf(acceptExistingRequest(tx, winner, rootID, expected))
	}
	if _, candidateValidateErr := contract.RequestDeadline(candidate, rootID); candidateValidateErr != nil {
		return operationRequest{}, prooferr.Classify(task.ErrInvariantFault, fmt.Errorf("constructed inspection request invalid: %w", candidateValidateErr))
	}
	return operationRequest{record: candidate, digest: contract.RequestDigest(candidate), deadline: created.Add(contract.InspectionTimeout(candidate.Binding))}, nil
}

// Request returns a deep copy of the immutable request record.
func (o *Operation) Request() contract.RequestRecord {
	if o == nil {
		return contract.RequestRecord{}
	}
	return contract.CloneRequestRecord(o.request)
}

// Digest returns the canonical digest of request.json.
func (o *Operation) Digest() string {
	if o == nil {
		return ""
	}
	return o.digest
}

// Deadline returns the immutable admission deadline.
func (o *Operation) Deadline() time.Time {
	if o == nil {
		return time.Time{}
	}
	return o.deadline
}

// Expired reports whether now is at or after the persisted deadline.
func (o *Operation) Expired(now time.Time) bool {
	if o == nil || now.IsZero() {
		return true
	}
	return !now.Before(o.deadline)
}

// Close releases the operation journal handle.
func (o *Operation) Close() error {
	if o == nil || o.control == nil {
		return nil
	}
	return o.control.Close()
}

// ClaimSubmission creates the single-use supervisor admission permit. An
// existing guard never yields authority, even when its bytes match.
func (o *Operation) ClaimSubmission(now time.Time) (*SubmissionPermit, error) {
	return o.ClaimSubmissionContext(context.Background(), now)
}

// ClaimSubmissionContext creates the single-use submission permit while
// honoring the caller's lifetime for the durable claim transaction.
func (o *Operation) ClaimSubmissionContext(ctx context.Context, now time.Time) (*SubmissionPermit, error) {
	if err := o.checkClaimTime(now); err != nil {
		return nil, err
	}
	created, err := o.claimGuardContext(ctx, recordname.Submission, now, func(createdAt string) any {
		return contract.SubmissionRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: o.Digest(), CreatedAt: createdAt}
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, task.ErrAlreadySubmitted
	}
	return &SubmissionPermit{
		state:      new(permit.OneShot),
		rootID:     o.request.RootID,
		taskID:     o.request.IdentityID(),
		queueGroup: o.request.Group,
		supervisor: o.request.Binding.Supervisor,
	}, nil
}

// SubmissionClaimedContext reports whether the create-once submission guard
// is claimed. A present claim is validated and proven; a direct absence is
// false; a failed proof is uncertain durability and never a claim.
func (o *Operation) SubmissionClaimedContext(ctx context.Context) (bool, error) {
	if o == nil || o.control == nil {
		return false, os.ErrClosed
	}
	createdFloor, err := contract.CanonicalTimestamp("inspection creation", o.request.CreatedAt)
	if err != nil {
		return false, task.ErrEvidenceFault
	}
	return taskdir.ControlValue(o.reader(ctx), func(tx *taskdir.ControlTransaction) (bool, error) {
		return readExistingClaim(tx, recordname.Submission, o.digest, createdFloor, o.deadline)
	})
}

// ClaimStart creates the single-use worker start permit. An existing guard
// never yields authority, even when its bytes match.
func (o *Operation) ClaimStart(now time.Time) (*StartPermit, error) {
	return o.ClaimStartContext(context.Background(), now)
}

// ClaimStartContext creates the single-use worker start permit while honoring
// the caller's lifetime for the durable claim transaction.
func (o *Operation) ClaimStartContext(ctx context.Context, now time.Time) (*StartPermit, error) {
	if err := o.checkClaimTime(now); err != nil {
		return nil, err
	}
	created, err := o.claimGuardContext(ctx, recordname.Start, now, func(createdAt string) any {
		return contract.StartRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: o.Digest(), CreatedAt: createdAt}
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, task.ErrAlreadyStarted
	}
	return &StartPermit{state: new(permit.OneShot)}, nil
}

func (o *Operation) checkClaimTime(now time.Time) error {
	if o == nil || o.control == nil {
		return task.ErrInvalidPermit
	}
	if now.IsZero() {
		return contract.ErrInvalidAdmissionTime
	}
	created, err := contract.CanonicalTimestamp("inspection creation", o.request.CreatedAt)
	if err != nil || now.Before(created) {
		return contract.ErrInvalidAdmissionTime
	}
	if !now.Before(o.deadline) {
		return contract.ErrAdmissionExpired
	}
	return nil
}

func (o *Operation) claimGuardContext(ctx context.Context, name string, now time.Time, makeRecord func(string) any) (bool, error) {
	if o == nil || o.control == nil {
		return false, os.ErrClosed
	}
	if makeRecord == nil {
		return false, task.ErrInvariantFault
	}
	createdAt := contract.CanonicalNow(now)
	createdFloor, floorErr := contract.CanonicalTimestamp("inspection creation", o.request.CreatedAt)
	if floorErr != nil {
		return false, task.ErrEvidenceFault
	}
	if !createdFloor.Before(o.deadline) {
		return false, task.ErrEvidenceFault
	}
	// The persisted deadline and caller-supplied claim timestamp share the
	// caller's admission clock. Translate their remaining interval onto this
	// transaction's wall clock so lock wait consumes the same authority window.
	claimStarted := time.Now()
	claimDeadline := claimStarted.Add(o.deadline.Sub(now))
	claimCtx, cancel, contextErr := claimTransactionContext(ctx, claimDeadline)
	if contextErr != nil {
		return false, contextErr
	}
	defer cancel()
	records, lifetimeErr := o.controlLifetime(true)
	if lifetimeErr != nil {
		return false, lifetimeErr
	}
	var created bool
	err := records.WithLifetimeLaunchPermissionOrReplayContext(claimCtx, func(tx *taskdir.ControlTransaction) error {
		exists, readErr := readExistingClaim(tx, name, o.digest, createdFloor, o.deadline)
		if readErr != nil {
			return readErr
		}
		if err := claimContextErr(claimCtx); err != nil {
			// The claim's deadline or cancellation is independent of the
			// claim record just read.
			return tx.Independent(err)
		}
		if exists {
			return nil
		}
		return os.ErrNotExist
	}, func(tx *taskdir.ControlTransaction) error {
		record := makeRecord(createdAt)
		if validateErr := claimrecord.ValidateOperation(record, o.digest, createdFloor, o.deadline); validateErr != nil {
			return validateErr
		}
		if !time.Now().Before(claimDeadline) {
			return tx.Refuse(contract.ErrAdmissionExpired)
		}
		if err := claimContextErr(claimCtx); err != nil {
			return err
		}
		var putErr error
		created, putErr = tx.Put(name, record)
		return putErr
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

func claimTransactionContext(ctx context.Context, deadline time.Time) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		return nil, nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !time.Now().Before(deadline) {
		return nil, nil, contract.ErrAdmissionExpired
	}
	claimCtx, cancel := context.WithDeadline(ctx, deadline)
	return claimCtx, cancel, nil
}

func claimContextErr(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func readExistingClaim(tx *taskdir.ControlTransaction, name, requestSHA string, createdFloor, deadline time.Time) (bool, error) {
	var record any
	switch name {
	case recordname.Submission:
		record = new(contract.SubmissionRecord)
	case recordname.Start:
		record = new(contract.StartRecord)
	default:
		return false, tx.Refuse(task.ErrInvariantFault)
	}
	readErr := tx.Read(name, record)
	if task.RecordAbsent(readErr) {
		return false, nil
	}
	if readErr != nil {
		err := admissionread.Fault(tx, readErr)
		if prooferr.DecisionIs(err, task.ErrEvidenceFault) {
			return false, fmt.Errorf("invalid persisted %s: %w", name, err)
		}
		return false, err
	}
	if validateErr := claimrecord.ValidateOperation(record, requestSHA, createdFloor, deadline); validateErr != nil {
		return false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid persisted %s: %w", name, validateErr))
	}
	// The first claim may have linked this guard before a failed barrier.
	// The transaction proves this read before it returns, so a replay is
	// classified only over a proven guard.
	return true, nil
}

// SubmissionPermit authorizes one already-recorded submission intent. The
// identity and supervisor binding are copied from the saved request at claim
// time and are never supplied by the pueue caller.
type SubmissionPermit struct {
	state      *permit.OneShot
	rootID     string
	taskID     string
	queueGroup string
	supervisor supervisorref.SupervisorRef
}

// ConsumeInspectionSubmission marks the submission permit consumed before an
// external supervisor mutation. Its name is action-specific so this permit
// cannot satisfy pueue's group or stop interface.
func (p *SubmissionPermit) ConsumeInspectionSubmission() error {
	if p == nil {
		return task.ErrInvalidPermit
	}
	return p.state.Use()
}

// InspectionSubmissionRootID returns the root identity saved in the request.
func (p *SubmissionPermit) InspectionSubmissionRootID() string {
	if p == nil {
		return ""
	}
	return p.rootID
}

// InspectionSubmissionTaskID returns the task identity saved in the request.
func (p *SubmissionPermit) InspectionSubmissionTaskID() string {
	if p == nil {
		return ""
	}
	return p.taskID
}

// InspectionQueueGroup returns the queue group saved in the request.
func (p *SubmissionPermit) InspectionQueueGroup() string {
	if p == nil {
		return ""
	}
	return p.queueGroup
}

// InspectionSubmissionSupervisor returns the supervisor binding saved in the
// request. The value is returned by copy.
func (p *SubmissionPermit) InspectionSubmissionSupervisor() supervisorref.SupervisorRef {
	if p == nil {
		return supervisorref.SupervisorRef{}
	}
	return p.supervisor
}

// Consume retains the journal-level one-shot API for callers that consume a
// submission permit directly. The pueue boundary uses the action-specific
// method above.
func (p *SubmissionPermit) Consume() error {
	return p.ConsumeInspectionSubmission()
}

var _ pueue.InspectionSubmissionPermit = (*SubmissionPermit)(nil)

// StartPermit authorizes one already-recorded worker start intent.
type StartPermit struct{ state *permit.OneShot }

// Consume marks the start permit consumed before any external action.
func (p *StartPermit) Consume() error {
	if p == nil {
		return task.ErrInvalidPermit
	}
	return p.state.Use()
}
