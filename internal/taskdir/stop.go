package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

type (
	stopState struct {
		mu                 sync.Mutex
		maintenance        *filelease.LockFile
		request            stoprecord.StopRequestRecord
		consumed, released bool
		releaseErr         error
	}
	// StopPermit is granted only to the newly durable request creator. Copies share
	// private one-use state; saved requests and receipts cannot reconstruct it.
	StopPermit struct{ state *stopState }
)

func (p *StopPermit) TaskID() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.request.TaskID
}

func (p *StopPermit) RequestID() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.request.RequestID
}

func (p *StopPermit) Request() (*stoprecord.StopRequestRecord, error) {
	if p == nil || p.state == nil {
		return nil, task.ErrInvalidPermit
	}
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return nil, task.ErrInvalidPermit
	}
	r := s.request
	if r.NumericTaskID != nil {
		id := *r.NumericTaskID
		r.NumericTaskID = &id
	}
	return &r, nil
}

func (p *StopPermit) Consume() error {
	if p == nil || p.state == nil {
		return task.ErrInvalidPermit
	}
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return task.ErrInvalidPermit
	}
	if s.consumed {
		return task.ErrPermitAlreadyUsed
	}
	s.consumed = true
	return nil
}

func (p *StopPermit) Release() error {
	if p == nil || p.state == nil {
		return nil
	}
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.released {
		s.released = true
		s.releaseErr = s.maintenance.Unlock()
	}
	return s.releaseErr
}

func (td *TaskDir) PrepareStop(requestID, cause string, deadline time.Time) (*StopPermit, error) {
	return td.PrepareStopContext(context.Background(), requestID, cause, deadline)
}

// PrepareStopContext retains the caller's cancellation through durable request
// publication. TaskDir remains the sole writer and grant owner for the request.
func (td *TaskDir) PrepareStopContext(ctx context.Context, requestID, cause string, deadline time.Time) (_ *StopPermit, resultErr error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := stopbinding.ValidatePreparation(requestID, cause); err != nil {
		return nil, err
	}
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		return nil, err
	}
	granted := false
	defer func() {
		if !granted {
			td.store.finishConnectorMaintenance(&resultErr)
		}
	}()
	r, err := td.newStopRequestContext(ctx, requestID, cause, deadline)
	if err != nil {
		return nil, err
	}
	existing, err := td.ReadStopRequest(requestID)
	if err == nil {
		return nil, td.classifyExistingStopRequest(existing, r)
	}
	if !task.RecordAbsent(err) {
		return nil, td.stopReadRefusal(err)
	}
	data, err := recordcodec.MarshalControl(r)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(td.Dir, "stop")
	if err = td.store.mkdirContext(ctx, dir, td.store.faultInjector); err != nil {
		return nil, err
	}
	_, cleanup, err := td.store.stageReaderContext(ctx, dir, requestID+stopinventory.RequestSuffix, bytes.NewReader(data), td.store.faultInjector)
	if stageoutcome.Winner(err, cleanup) {
		// The losing stage already removed itself and barriered the
		// directory; the concurrent winner must still carry this request.
		winner, readErr := td.ReadStopRequest(requestID)
		if readErr != nil {
			return nil, prooferr.JoinOutcome(td.stopReadRefusal(readErr), cleanup)
		}
		return nil, prooferr.JoinOutcome(td.classifyExistingStopRequest(winner, r), cleanup)
	}
	if err = errors.Join(err, cleanup); err != nil {
		return nil, err
	}
	granted = true
	return &StopPermit{state: &stopState{maintenance: td.store.maintLock, request: *r}}, nil
}

func (td *TaskDir) newStopRequestContext(ctx context.Context, id, cause string, deadline time.Time) (*stoprecord.StopRequestRecord, error) {
	req, meta, spec, hash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, td.store.visibleRecordRefusal(td.Dir, err)
	}
	_, err = td.readWinnerContext(ctx, meta, spec, hash, ProveControlReads)
	if err == nil {
		// The outcome suppresses this stop, so it is proven durable first.
		if err = td.acknowledgeRecord("outcome.json"); err != nil {
			return nil, err
		}
		return nil, task.ErrTerminalTask
	}
	if !errors.Is(err, errNoOutcome) {
		return nil, err
	}
	supervisor := meta.SupervisorConfig
	label := submission.Label(td.store.RootID, td.TaskID)
	submit, err := td.ReadSubmission()
	if err == nil {
		supervisor, label = submit.Supervisor, submit.Label
	} else if !task.RecordAbsent(err) {
		return nil, td.store.visibleRecordRefusal(td.Dir, err)
	}
	identity := stopbinding.Identity{RootID: td.store.RootID, TaskID: td.TaskID, RequestID: id, SpecSHA256: spec, MetaSHA256: hash}
	r, err := identity.Request(req, cause, label, supervisor, persisttime.Timestamp)
	if err != nil {
		return nil, err
	}
	receipt, receiptErr := td.ReadSupervisorReceipt()
	if receiptErr == nil {
		numeric := receipt.NumericTaskID
		r.NumericTaskID = &numeric
	} else if !task.RecordAbsent(receiptErr) {
		return nil, td.store.visibleRecordRefusal(td.Dir, receiptErr)
	}
	if !deadline.IsZero() {
		r.Deadline = deadline.UTC().Format(time.RFC3339Nano)
	}
	if err = stoprecord.ValidateStopRequestRecord(r); err != nil {
		return nil, err
	}
	if silencepolicy.IsDeadlineStopCause(cause) {
		var start startrecord.ProviderStartRecord
		if err = td.store.readRecord(filepath.Join(td.Dir, "provider.start"), &start); err != nil {
			return nil, td.store.visibleRecordRefusal(td.Dir, err)
		}
	}
	return r, nil
}

func (td *TaskDir) stopReadRefusal(err error) error {
	stopDir, taskDir := stopbinding.RefusalScope(err)
	if stopDir {
		err = td.store.visibleRecordRefusal(filepath.Join(td.Dir, stopDirectory), err)
		if !taskDir || errors.Is(err, prooferr.ErrUncertainDurability) {
			return err
		}
	}
	return td.store.visibleRecordRefusal(td.Dir, err)
}

func (td *TaskDir) ReadStopRequest(id string) (*stoprecord.StopRequestRecord, error) {
	if err := stoprecord.ValidateStopRequestID(id); err != nil {
		return nil, err
	}
	var r stoprecord.StopRequestRecord
	if err := td.store.readRecord(filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix), &r); err != nil {
		return nil, err
	}
	if err := stoprecord.ValidateStopRequestRecord(&r); err != nil {
		return nil, recordfault.Content(err)
	}
	req, meta, spec, hash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, stopbinding.DependencyError(err)
	}
	identity := stopbinding.Identity{RootID: td.store.RootID, TaskID: td.TaskID, RequestID: id, SpecSHA256: spec, MetaSHA256: hash}
	if err = identity.Match(&r, req, meta); err != nil {
		return nil, err
	}
	if r.NumericTaskID != nil {
		receipt, e := td.ReadSupervisorReceipt()
		if e != nil {
			return nil, stopbinding.DependencyError(e)
		}
		if err = stopbinding.MatchTarget(*r.NumericTaskID, receipt); err != nil {
			return nil, err
		}
	}
	return &r, nil
}

func (td *TaskDir) stopEvidence(id string) (*stoprecord.StopRequestRecord, string, *supervisorreceipt.SupervisorReceipt, error) {
	r, err := td.ReadStopRequest(id)
	if err != nil {
		return nil, "", nil, err
	}
	if r.NumericTaskID == nil {
		// A request without an already-saved target can never acquire a
		// supervisor reply or termination observation. A later receipt belongs
		// to a separately authorized request and must not upgrade this one.
		return nil, "", nil, taskfault.ErrIdentityMismatch
	}
	data, err := td.store.readBytes(filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, "", nil, err
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		return nil, "", nil, stopbinding.DependencyError(err)
	}
	return r, taskdigest.ComputeSHA256(data), receipt, nil
}

func (td *TaskDir) stopEvidenceContext(ctx context.Context, id string) (*stoprecord.StopRequestRecord, string, *supervisorreceipt.SupervisorReceipt, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	r, err := td.ReadStopRequest(id)
	if err != nil {
		return nil, "", nil, td.stopReadRefusal(err)
	}
	if err = ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	if r.NumericTaskID == nil {
		return nil, "", nil, td.stopReadRefusal(taskfault.ErrIdentityMismatch)
	}
	data, err := td.store.readBytes(filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, "", nil, td.stopReadRefusal(err)
	}
	if err = ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	// Callers publish a stop reply or observation naming this request and
	// receipt, so both are proven first: a crash must not keep the dependent
	// record and drop the request it names.
	if err = td.acknowledgeRecord(filepath.Join(stopDirectory, id+stopinventory.RequestSuffix)); err != nil {
		return nil, "", nil, err
	}
	receipt, err := td.ReadDurableSupervisorReceipt()
	if err != nil {
		// The request was already acknowledged above.
		return nil, "", nil, stopbinding.DependencyError(err)
	}
	if err = ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	return r, taskdigest.ComputeSHA256(data), receipt, nil
}

func (td *TaskDir) ReadStopReply(id string) (*stoprecord.StopReplyRecord, error) {
	request, digest, receipt, err := td.stopEvidence(id)
	if err != nil {
		return nil, err
	}
	var r stoprecord.StopReplyRecord
	if err = td.store.readRecord(filepath.Join(td.Dir, "stop", id+stopinventory.ReplySuffix), &r); err != nil {
		return nil, err
	}
	if err = stoprecord.ValidateStopReplyRecord(&r); err != nil {
		return nil, recordfault.Content(err)
	}
	evidence := stopbinding.Evidence{Request: request, Digest: digest, Receipt: receipt}
	if err = evidence.MatchReply(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (td *TaskDir) ReadStopObservation(id string) (*stoprecord.StopObservedRecord, error) {
	request, digest, receipt, err := td.stopEvidence(id)
	if err != nil {
		return nil, err
	}
	var r stoprecord.StopObservedRecord
	if err = td.store.readRecord(filepath.Join(td.Dir, "stop", id+stopinventory.ObservedSuffix), &r); err != nil {
		return nil, err
	}
	if err = stoprecord.ValidateStopObservedRecord(&r); err != nil {
		return nil, recordfault.Content(err)
	}
	evidence := stopbinding.Evidence{Request: request, Digest: digest, Receipt: receipt}
	if err = evidence.MatchObservation(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ReadStopRecords enumerates the task's rooted stop records within
// stopinventory.MaxStopRecords and stopinventory.MaxStopInspectionBytes. It validates every discovered
// request and optional side record; absent replies or observations remain nil
// so callers can report unknown state without fabricating facts.
func (td *TaskDir) ReadStopRecords() ([]taskfacts.StopRecord, error) {
	if _, _, _, _, err := td.loadAndValidatePreparedSet(); err != nil {
		return nil, stopbinding.TaskFailure(err)
	}
	ids, err := td.discoverStopRecordIDs()
	if err != nil {
		return nil, err
	}
	if err = ids.Validate(); err != nil {
		return nil, err
	}
	return td.readStopRecordRows(ids)
}

// ReadDurableStopRecordsContext is ReadStopRecords for a caller that acts on
// a stop it finds, such as handing a session to a successor after a
// terminated budget stop. One barrier of the stop directory after the reads
// proves every record returned; no record costs no barrier. Reports and
// offers keep ReadStopRecords.
func (td *TaskDir) ReadDurableStopRecordsContext(ctx context.Context) ([]taskfacts.StopRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	records, err := td.ReadStopRecords()
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, td.stopReadRefusal(err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	if err = td.store.acknowledgeDirectory(filepath.Join(td.Dir, stopDirectory)); err != nil {
		return nil, err
	}
	return records, nil
}

func (td *TaskDir) discoverStopRecordIDs() (ids stopinventory.IDs, resultErr error) {
	ids = stopinventory.New()
	stopDir, err := td.store.openDir(filepath.Join(td.Dir, "stop"))
	if task.RecordAbsent(err) {
		return ids, nil
	}
	if err != nil {
		return stopinventory.IDs{}, recordfault.Open(err)
	}
	// Stop discovery has no caller context; the shared scanner owns Close.
	resultErr = dirscan.Scan(dirscan.NotCanceled, stopDir, func(name string) error {
		if strayfile.Foreign(stopDir, name) {
			return nil
		}
		return ids.Add(name)
	})
	if resultErr != nil {
		return stopinventory.IDs{}, resultErr
	}
	return ids, nil
}

func (td *TaskDir) reserveStopRecord(id, suffix string, budget *stopinventory.Budget) error {
	data, err := td.store.readBytes(filepath.Join(td.Dir, "stop", id+suffix), controlrecord.MaxControlRecordSize)
	if err != nil {
		return recordfault.Bounded(err)
	}
	return budget.Reserve(data)
}

func (td *TaskDir) readStopRecordRows(recordIDs stopinventory.IDs) ([]taskfacts.StopRecord, error) {
	ids := recordIDs.Requests()
	budget := stopinventory.Budget{}
	rows := make([]taskfacts.StopRecord, 0, len(ids))
	for _, id := range ids {
		row, err := td.readStopRecordRow(id, recordIDs, &budget)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (td *TaskDir) readStopRecordRow(id string, recordIDs stopinventory.IDs, budget *stopinventory.Budget) (taskfacts.StopRecord, error) {
	if err := td.reserveStopRecord(id, stopinventory.RequestSuffix, budget); err != nil {
		return taskfacts.StopRecord{}, err
	}
	request, err := td.ReadStopRequest(id)
	if err != nil {
		return taskfacts.StopRecord{}, err
	}
	row := taskfacts.StopRecord{Request: request}
	if recordIDs.HasReply(id) {
		if err = td.reserveStopRecord(id, stopinventory.ReplySuffix, budget); err != nil {
			return taskfacts.StopRecord{}, err
		}
		row.Reply, err = td.ReadStopReply(id)
		if err != nil {
			return taskfacts.StopRecord{}, err
		}
	}
	if recordIDs.HasObservation(id) {
		if err = td.reserveStopRecord(id, stopinventory.ObservedSuffix, budget); err != nil {
			return taskfacts.StopRecord{}, err
		}
		row.Observation, err = td.ReadStopObservation(id)
		if err != nil {
			return taskfacts.StopRecord{}, err
		}
	}
	return row, nil
}

// RecordStopReplyContext records an acknowledgment while honoring the caller's
// observation lifetime.
func (td *TaskDir) RecordStopReplyContext(ctx context.Context, id string, facts stoprecord.StopReplyFacts) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := td.store.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	request, digest, receipt, err := td.stopEvidenceContext(ctx, id)
	if err != nil {
		return err
	}
	evidence := stopbinding.Evidence{Request: request, Digest: digest, Receipt: receipt}
	r, err := evidence.NewReply(id, facts, persisttime.Timestamp)
	if err != nil {
		return err
	}
	return td.recordSameContext(ctx, filepath.Join("stop", id+stopinventory.ReplySuffix), r, func() (bool, error) {
		old, e := td.ReadStopReply(id)
		if e != nil {
			return false, e
		}
		return stopbinding.SameReply(old, r), nil
	})
}

// RecordStopObservationContext records independently observed termination with
// the caller's bounded observation lifetime.
func (td *TaskDir) RecordStopObservationContext(ctx context.Context, id string, facts stoprecord.StopObservationFacts) (resultErr error) {
	if !facts.Terminated || facts.State != "ended" {
		return taskfault.ErrIdentityMismatch
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	owner, err := td.AcquireLifetimeOwner(ctx)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if err != nil {
		return err
	}
	return td.recordStopObservationOwned(ctx, id, facts)
}

// recordStopObservationOwned evaluates lifetime readiness and commits the
// observation under the same exclusive lifetime-owner lease. This closes the
// race where a guardian could publish a registration after a readiness check.
func (td *TaskDir) recordStopObservationOwned(ctx context.Context, id string, facts stoprecord.StopObservationFacts) error {
	ready, err := td.proveStopTerminationReadyContext(ctx)
	if err != nil {
		return err
	}
	if !ready {
		return task.ErrSessionBusy
	}
	request, digest, receipt, err := td.stopEvidenceContext(ctx, id)
	if err != nil {
		return err
	}
	evidence := stopbinding.Evidence{Request: request, Digest: digest, Receipt: receipt}
	r, err := evidence.NewObservation(id, facts, persisttime.Timestamp)
	if err != nil {
		return err
	}
	return td.recordSameContext(ctx, filepath.Join("stop", id+stopinventory.ObservedSuffix), r, func() (bool, error) {
		old, e := td.ReadStopObservation(id)
		if e != nil {
			return false, e
		}
		return stopbinding.SameObservation(old, r), nil
	})
}

// classifyExistingStopRequest compares a create-once stop request winner with
// this candidate. The winner is acknowledged durable before either result: a
// failed earlier publication can leave it visible without its directory
// barrier, and an unproven winner is neither a conflict nor a prior request.
func (td *TaskDir) classifyExistingStopRequest(existing, candidate *stoprecord.StopRequestRecord) error {
	if err := td.acknowledgeRecord(filepath.Join("stop", candidate.RequestID+stopinventory.RequestSuffix)); err != nil {
		return err
	}
	return stopbinding.ClassifyExisting(existing, candidate)
}
