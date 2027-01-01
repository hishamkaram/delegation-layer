package taskread

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	taskobserve "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe"
	taskcurrentqueue "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"
	taskcurrentview "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
)

// Reader borrows a validated store. Its caller owns Close and final root-guard
// validation before releasing any response bytes.
type Reader struct {
	Store       *taskdir.ReadOnlyStore
	Queue       taskcurrentqueue.CurrentQueueReader
	Catalog     commonprovider.Catalog
	Registry    predicate.Registry
	Environment []string
}

func (r Reader) Read(ctx context.Context, request Request) (response Response, observation *taskcurrentview.CurrentTaskObservation, resultErr error) {
	response = Response{Version: 1, Operation: request.Operation, RootToken: request.ExpectedRoot, TaskID: request.TaskID}
	if ctx == nil {
		return response, nil, Classify("request", context.Canceled)
	}
	if r.Store == nil {
		return response, nil, Failure(InvalidRequest, "request", errors.New("native task reader is unavailable"))
	}
	if err := Validate(request); err != nil {
		return response, nil, Failure(InvalidRequest, "request", err)
	}
	guard, err := r.Store.BorrowNativeReadContext(ctx, request.ExpectedRoot)
	if err != nil {
		return response, nil, Classify("guard", err)
	}
	defer func() {
		if guardErr := guard.Validate(ctx); guardErr != nil {
			response, observation = Response{}, nil
			resultErr = errors.Join(resultErr, Classify("guard", guardErr))
		}
	}()
	if request.Operation == List {
		response.History, err = r.list(ctx, request)
		return response, nil, readError("history", err)
	}
	return r.readTask(ctx, request, response)
}

func (r Reader) readTask(ctx context.Context, request Request, response Response) (_ Response, observation *taskcurrentview.CurrentTaskObservation, resultErr error) {
	facts, err := r.Store.ReadTaskEvidence(ctx, request.TaskID)
	if err != nil {
		return response, nil, taskEvidenceFailure(err, facts.Exists)
	}
	if !facts.Exists {
		return response, nil, Failure(TaskNotFound, "task", os.ErrNotExist)
	}
	switch request.Operation {
	case List:
		return response, nil, Failure(InvalidRequest, "request", task.ErrInvariantFault)
	case Show:
		records, readErr := r.Store.ReadTaskReadRecords(ctx, request.TaskID)
		if readErr == nil {
			response.Task = &TaskDetails{Request: records.Request, EffectiveConfig: records.Meta.EffectiveConfig, Containment: records.Meta.Containment, Approval: records.Meta.Approval, CreatedAt: records.Meta.CreatedAt, SpecSHA256: records.SpecSHA256, MetaSHA256: records.MetaSHA256}
		}
		err = readErr
	case Status:
		current, readErr := taskobserve.ObserveCurrentTaskContext(ctx, r.Store, r.Queue, r.Catalog, request.TaskID)
		if current.Version != 0 {
			observation = &current
		}
		err = readErr
	case Events:
		err = r.events(ctx, request, &response)
	case Logs:
		err = r.logs(ctx, request, &response)
	case Result:
		err = r.result(ctx, request, facts, &response)
	}
	return response, observation, readError("observe", err)
}

func readError(stage string, err error) error {
	if err == nil {
		return nil
	}
	return Classify(stage, err)
}

func (r Reader) events(ctx context.Context, request Request, response *Response) error {
	state, err := r.Store.ReadTaskInteractionState(ctx, request.TaskID)
	if err != nil {
		return err
	}
	if state == nil {
		return taskinteraction.ErrInteractionUnavailable
	}
	_, events, cursor, err := r.Store.ReadTaskInteraction(ctx, request.TaskID, request.After)
	if err != nil {
		return err
	}
	if events == nil {
		events = []taskinteraction.InteractionEvent{}
	}
	response.Interaction, response.Events, response.EventCursor = state, &events, &cursor
	return nil
}

func (r Reader) logs(ctx context.Context, request Request, response *Response) error {
	if request.Stream == "" {
		descriptors, err := r.Store.ReadTaskLogDescriptors(ctx, request.TaskID)
		if err == nil {
			response.Logs = &descriptors
		}
		return err
	}
	offset := request.Offset
	if request.Cursor != "" {
		value, err := logrange.Offset(request.Cursor)
		if err != nil || (request.OffsetSet && value != offset) {
			return errors.Join(logrange.ErrCursor, err)
		}
		offset = value
	}
	limit := request.Limit
	if limit == 0 {
		limit = int(logrange.MaxBytes)
	}
	value, err := r.Store.ReadTaskLogRange(ctx, request.TaskID, request.Stream, offset, int64(limit), request.Cursor)
	if err != nil {
		return err
	}
	response.LogRange = &LogRange{Stream: value.Stream, Offset: value.Offset, Length: value.Length, ObservedSize: value.ObservedSize, Sealed: value.Sealed, WholeSHA256: value.WholeSHA256, RangeSHA256: value.RangeSHA256, Cursor: value.Cursor, Data: value.Data, EndOfObservedFile: value.Offset+value.Length == value.ObservedSize}
	return nil
}

func (r Reader) result(ctx context.Context, request Request, facts taskfacts.TaskEvidence, response *Response) (resultErr error) {
	if facts.Inspection == nil || facts.Inspection.Outcome == nil || facts.Inspection.Publication != task.PublicationCommitted {
		return Failure(ResultUnavailable, "result", task.ErrNoSeal)
	}
	descriptor := facts.Inspection.Outcome.Payload
	if request.Descriptor == nil || *request.Descriptor != descriptor {
		return task.ErrRequestConflict
	}
	file, err := r.Store.OpenTaskPayload(ctx, request.TaskID, descriptor)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	limit := request.Limit
	if limit == 0 {
		limit = int(resultread.MaxRangeBytes)
	}
	value, err := resultread.Read(ctx, file, descriptor, request.Offset, int64(limit))
	if err == nil {
		response.ResultRange = &value
	}
	return err
}

// queryFailure keeps the code of every refused history query. Only a cursor
// that the query did not issue has the code's text.
func queryFailure(err error) *Error {
	failure := Failure(InvalidCursor, "history-query", err)
	if !prooferr.Explains(history.ErrCursor, err) {
		failure.Message = "Delegate could not run this history query. Check its filters and its cursor, or run it again without them. If it still fails, report this failure."
	}
	return failure
}

func (r Reader) list(ctx context.Context, request Request) (_ *HistoryPage, resultErr error) {
	pin, err := r.Store.PinRootContext(ctx)
	if err != nil {
		return nil, err
	}
	catalog, err := history.Open(ctx, history.Options{Root: r.Store.Root(), ExpectedRoot: &pin, Registry: r.Registry, Environment: r.Environment})
	if catalog != nil {
		defer func() { resultErr = errors.Join(resultErr, catalog.Close()) }()
	}
	if err != nil {
		return nil, err
	}
	if _, err = catalog.ScanAndObserve(ctx); err != nil && !errors.Is(err, history.ErrNotWriter) {
		return nil, err
	}
	page, err := catalog.Query(ctx, history.Query{Kind: indexrecord.IndexLocal, Search: request.Search, Admission: request.Admission, Liveness: request.Liveness, Publication: request.Publication, Status: request.Status, After: request.Cursor, Limit: request.Limit})
	if err != nil {
		return nil, queryFailure(err)
	}
	result := &HistoryPage{
		Entries: []HistoryEntry{}, NextCursor: page.Next, EOF: page.Next == "", Complete: page.Next == "" && !page.Progress.Incomplete,
		Progress: HistoryProgress{Indexed: page.Progress.Indexed, Observed: page.Progress.Observed, Faults: page.Progress.Faults, Unobserved: page.Progress.Unobserved, Incomplete: page.Progress.Incomplete},
	}
	if !page.Progress.LastScan.IsZero() {
		result.Progress.LastScan = page.Progress.LastScan.UTC().Format(time.RFC3339Nano)
	}
	for _, row := range page.Rows {
		entry := HistoryEntry{TaskID: row.TaskID, Provider: row.Metadata.Provider, Model: row.Metadata.Model, Effort: row.Metadata.Effort, Cwd: row.Metadata.Cwd, Fault: row.Fault}
		entry.Cwd, entry.CwdBase64, err = pathwire.EncodePathJSON(row.Metadata.Cwd)
		if err != nil {
			return nil, err
		}
		if row.Metadata.CreatedAtKnown {
			entry.CreatedAt = row.Metadata.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		if observed := row.Observation; observed != nil {
			entry.Admission, entry.Liveness, entry.Publication, entry.Status, entry.FailureCode = observed.Admission.String(), observed.Liveness.String(), observed.Publication.String(), observed.Status, observed.FailureCode
			entry.ObservedAt = observed.At.UTC().Format(time.RFC3339Nano)
		}
		if row.ObservationFault != "" {
			entry.Fault = row.ObservationFault
		}
		result.Entries = append(result.Entries, entry)
	}
	return result, nil
}
