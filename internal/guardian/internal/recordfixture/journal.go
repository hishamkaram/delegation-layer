package recordfixture

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// Script supplies initial evidence and the failures a journal will return.
type Script struct {
	ExistingCompletion       *lifetimerecord.LifetimeWorkerWaitRecord
	Timeline                 *guardiantimeline.Timeline
	AcknowledgeErr           error
	LaunchRefused            bool
	RegistrationErr          error
	RegistrationErrors       []error
	WorkerErrors             []error
	WorkerCommitOnError      bool
	ExistingWorker           *lifetimerecord.LifetimeWorkerRecord
	WorkerWaitErrors         []error
	WorkerWaitConflictResult lifetimerecord.LifetimeWorkerWaitResult
	WorkerWaitObservedAt     string
	WorkerRecordEntered      chan struct{}
	WorkerRecordRelease      <-chan struct{}
	CleanupRelease           <-chan struct{}
	LaunchErr                error
	LaunchErrors             []error
	TerminationErr           error
	TerminationErrors        []error
	TerminationCommitOnError bool
	ExistingRegistration     *lifetimerecord.LifetimeRegistrationRecord
	RegistrationReadErr      error
	ExistingIntent           *lifetimerecord.LifetimeIntentRecord
	ExistingTermination      *lifetimerecord.LifetimeTerminationRecord
	TerminationReadErr       error
	UnlaunchedReadErr        error
	InvalidLaunchRecord      bool
	OwnerKind                string
	// registrationReadErrAfterWrite arms registrationReadErr at the first
	// registration write, after the guardian's pre-scope placement read.
	RegistrationReadErrAfterWrite error
	// registrationPlacement, when set, replaces the echoed placement to model
	// a foreign same-scope registration.
	RegistrationPlacement *lifetimeplacement.LifetimeCustodyPlacement
	// registrationCommitOnError publishes a failed registration write.
	RegistrationCommitOnError bool
	// registrationReadNil models a reader that returns neither record nor error.
	RegistrationReadNil bool
}

// Journal records calls and models replay over one owner’s stored evidence.
type Journal struct {
	script                    Script
	acknowledgements          int
	mu                        sync.Mutex
	intents                   []lifetimefacts.LifetimeIntentFacts
	registrations             []lifetimefacts.LifetimeRegistrationFacts
	workers                   []lifetimefacts.LifetimeWorkerFacts
	workerWaits               []lifetimefacts.LifetimeWorkerWaitFacts
	launches                  []lifetimefacts.LifetimeLaunchFacts
	terminations              []string
	intentErr                 error
	intentReadErr             error
	existingLaunches          []lifetimerecord.LifetimeLaunchRecord
	intentRecordContext       context.Context
	registrationRecordContext context.Context
	workerRecordContext       context.Context
	workerWaitRecordContext   context.Context
	intentReadContext         context.Context
	registrationReadContext   context.Context
	launchContextDeadline     time.Time
	terminationRecordContexts []context.Context
	terminationReadContext    context.Context
}

func New(script Script) *Journal { return &Journal{script: script} }

// Configure changes a scripted response atomically with respect to reads and
// writes. Callers must not retain the script or call the journal from edit.
func (r *Journal) Configure(edit func(*Script)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	edit(&r.script)
}

func (r *Journal) OwnerKind() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.script.OwnerKind
}

func (r *Journal) Event(name string) { r.script.Timeline.Add(name) }

func (r *Journal) Acknowledgements() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.acknowledgements
}

func (r *Journal) IntentCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.intents)
}

func (r *Journal) WorkerCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.workers)
}

func (r *Journal) Launches() []lifetimefacts.LifetimeLaunchFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.launches)
}

func (r *Journal) LaunchDeadline() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.launchContextDeadline
}

func (r *Journal) ReadLifetimeIntentContext(ctx context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.intentReadContext = ctx
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.intentReadErr != nil {
		return nil, r.intentReadErr
	}
	if r.script.ExistingIntent == nil {
		return nil, os.ErrNotExist
	}
	record := *r.script.ExistingIntent
	return &record, nil
}

func (r *Journal) ReadLifetimeTerminationContext(ctx context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.terminationReadContext = ctx
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.script.TerminationReadErr != nil {
		return nil, r.script.TerminationReadErr
	}
	if r.script.ExistingTermination == nil {
		return nil, os.ErrNotExist
	}
	record := *r.script.ExistingTermination
	return &record, nil
}

func (r *Journal) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.registrationReadContext = ctx
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.script.RegistrationReadErr != nil {
		return nil, r.script.RegistrationReadErr
	}
	if r.script.RegistrationReadNil {
		return nil, nil
	}
	if r.script.ExistingRegistration == nil {
		return nil, os.ErrNotExist
	}
	record := *r.script.ExistingRegistration
	record.CustodyPlacement = record.CustodyPlacement.Clone()
	return &record, nil
}

func (r *Journal) RecordLifetimeIntentContext(ctx context.Context, facts lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.intentRecordContext = ctx
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.intents = append(r.intents, facts)
	err := r.intentErr
	r.mu.Unlock()
	r.script.Timeline.Add("intent")
	if err != nil {
		return nil, err
	}
	return &lifetimerecord.LifetimeIntentRecord{TaskID: TaskID, ScopePlan: facts.ScopePlan}, nil
}

func (r *Journal) RecordLifetimeRegistrationContext(ctx context.Context, facts lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.registrationRecordContext = ctx
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.registrations = append(r.registrations, facts)
	if r.script.RegistrationReadErrAfterWrite != nil {
		r.script.RegistrationReadErr = r.script.RegistrationReadErrAfterWrite
		r.script.RegistrationReadErrAfterWrite = nil
	}
	err := r.script.RegistrationErr
	if len(r.script.RegistrationErrors) > 0 {
		err = r.script.RegistrationErrors[0]
		r.script.RegistrationErrors = r.script.RegistrationErrors[1:]
	}
	placement := facts.CustodyPlacement.Clone()
	if r.script.RegistrationPlacement != nil {
		placement = r.script.RegistrationPlacement.Clone()
	}
	record := &lifetimerecord.LifetimeRegistrationRecord{
		RootID:    RootID,
		TaskID:    TaskID,
		OwnerKind: r.script.OwnerKind,
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopeID:   facts.ScopeID,
		BootID:    facts.BootID,
		Deadline:  facts.Deadline.UTC().Format(time.RFC3339Nano),

		CustodyPlacement: placement,
	}
	if facts.Deadline.IsZero() {
		record.Deadline, record.Unlimited = "", true
	}
	if err == nil || r.script.RegistrationCommitOnError {
		stored := *record
		stored.CustodyPlacement = placement.Clone()
		r.script.ExistingRegistration = &stored
	}
	r.mu.Unlock()
	r.script.Timeline.Add("registration")
	if err != nil {
		return nil, err
	}
	return record, nil
}

func (r *Journal) RecordLifetimeWorkerContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.workerRecordContext = ctx
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.workers = append(r.workers, facts)
	var err error
	if len(r.script.WorkerErrors) > 0 {
		err = r.script.WorkerErrors[0]
		r.script.WorkerErrors = r.script.WorkerErrors[1:]
	}
	record := &lifetimerecord.LifetimeWorkerRecord{TaskID: TaskID, PID: facts.PID, ProcessStart: facts.ProcessStart}
	if r.script.ExistingWorker == nil && (err == nil || r.script.WorkerCommitOnError) {
		r.script.ExistingWorker = record
	}
	if r.script.ExistingWorker != nil {
		record = r.script.ExistingWorker
	}
	entered := r.script.WorkerRecordEntered
	release := r.script.WorkerRecordRelease
	r.mu.Unlock()
	r.script.Timeline.Add("worker-record")
	if entered != nil {
		close(entered)
	}
	if release != nil {
		select {
		case <-release:
		case <-r.script.CleanupRelease:
		}
	}
	if err != nil {
		return nil, err
	}
	return record, nil
}

func (r *Journal) RecordLifetimeWorkerWaitContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.workerWaitRecordContext = ctx
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.workerWaits = append(r.workerWaits, facts)
	var err error
	if len(r.script.WorkerWaitErrors) > 0 {
		err = r.script.WorkerWaitErrors[0]
		r.script.WorkerWaitErrors = r.script.WorkerWaitErrors[1:]
	}
	conflictResult := r.script.WorkerWaitConflictResult
	observedAt := r.script.WorkerWaitObservedAt
	r.mu.Unlock()
	r.script.Timeline.Add("worker-wait-record")
	if err != nil {
		return nil, err
	}
	if observedAt == "" {
		observedAt = facts.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	record := &lifetimerecord.LifetimeWorkerWaitRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             RootID,
		TaskID:             TaskID,
		RegistrationSHA256: strings.Repeat("a", 64),
		WorkerSHA256:       facts.WorkerSHA256,
		ChildPID:           facts.ChildPID,
		Result:             facts.Result,
		ExitCode:           facts.ExitCode,
		ObservedAt:         observedAt,
	}
	if conflictResult != "" {
		// A different durable winner: same identity, another classification.
		exitCode := -1
		record.Result, record.ExitCode = conflictResult, &exitCode
		return record, errors.Join(task.ErrLifetimeRecordConflict, task.ErrInvariantFault)
	}
	return record, nil
}

func (r *Journal) RecordLifetimeLaunch(facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	return r.RecordLifetimeLaunchContext(context.Background(), facts)
}

func (r *Journal) RecordLifetimeLaunchContext(ctx context.Context, facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	r.mu.Lock()
	r.launches = append(r.launches, facts)
	err := r.script.LaunchErr
	if len(r.script.LaunchErrors) > 0 {
		err = r.script.LaunchErrors[0]
		r.script.LaunchErrors = r.script.LaunchErrors[1:]
	}
	invalid := r.script.InvalidLaunchRecord
	r.launchContextDeadline = deadline
	r.mu.Unlock()
	r.script.Timeline.Add("launch-record")
	if err != nil {
		return nil, err
	}
	if invalid {
		return &lifetimerecord.LifetimeLaunchRecord{Sequence: facts.Sequence + 1, PID: facts.PID}, nil
	}
	return &lifetimerecord.LifetimeLaunchRecord{Sequence: facts.Sequence, PID: facts.PID}, nil
}

func (r *Journal) RecordLifetimeTerminationContext(ctx context.Context, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	r.mu.Lock()
	r.terminationRecordContexts = append(r.terminationRecordContexts, ctx)
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.terminations = append(r.terminations, cause)
	err := r.script.TerminationErr
	if len(r.script.TerminationErrors) > 0 {
		err = r.script.TerminationErrors[0]
		r.script.TerminationErrors = r.script.TerminationErrors[1:]
	}
	record := &lifetimerecord.LifetimeTerminationRecord{Cause: cause, ScopeEmpty: true}
	if err == nil || r.script.TerminationCommitOnError {
		r.script.ExistingTermination = record
	}
	r.mu.Unlock()
	r.script.Timeline.Add("termination-record")
	if err != nil {
		return nil, err
	}
	return record, nil
}

func (r *Journal) TerminationContexts() ([]context.Context, context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.terminationRecordContexts), r.terminationReadContext
}

func (r *Journal) BoundaryWriteContexts() (context.Context, context.Context, context.Context, context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.intentRecordContext, r.registrationRecordContext, r.workerRecordContext, r.workerWaitRecordContext
}

func (r *Journal) BoundaryReadContexts() (context.Context, context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.intentReadContext, r.registrationReadContext
}

func (r *Journal) RegistrationFacts() lifetimefacts.LifetimeRegistrationFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.registrations[0]
}

func (r *Journal) LaunchFacts() lifetimefacts.LifetimeLaunchFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.launches[0]
}

func (r *Journal) TerminationCauses() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.terminations...)
}

func (r *Journal) RecordedWorkerWaits() []lifetimefacts.LifetimeWorkerWaitFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]lifetimefacts.LifetimeWorkerWaitFacts(nil), r.workerWaits...)
}

func (r *Journal) RegistrationFactsSnapshot() []lifetimefacts.LifetimeRegistrationFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]lifetimefacts.LifetimeRegistrationFacts(nil), r.registrations...)
}

func (r *Journal) SetExistingRegistration(record *lifetimerecord.LifetimeRegistrationRecord) {
	r.mu.Lock()
	r.script.ExistingRegistration = record
	r.mu.Unlock()
}
