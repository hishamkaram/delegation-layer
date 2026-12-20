package guardian

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianbackoff "github.com/hishamkaram/delegation-layer/internal/guardian/internal/backoff"
	guardianreader "github.com/hishamkaram/delegation-layer/internal/guardian/internal/reader"
	guardianwaitfact "github.com/hishamkaram/delegation-layer/internal/guardian/internal/waitfact"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func (g *Guardian) startAndRecordWorker(ctx context.Context, reader *guardianreader.Reader, bootID string) (<-chan error, error) {
	if err := g.options.StartWorker(g.options.Worker); err != nil {
		stopErr := g.stopReader(ctx, reader)
		recoveryErr := g.recoverWithCause(ctx, fmt.Errorf("start lifetime worker: %w", err))
		return nil, errors.Join(err, stopErr, recoveryErr)
	}
	g.workerStarted = true
	if g.options.Worker.Process != nil {
		g.workerPID = g.options.Worker.Process.Pid
	}
	workerRef, err := g.options.ObserveWorker(g.options.Worker)
	if err != nil {
		// Without an exact identity the child can be stopped only before its
		// single Wait begins: until then its PID cannot be reused. The kill is
		// attempted once: SIGKILL to the caller's own unreaped child can fail
		// only with EPERM (ESRCH is success), which a retry cannot change.
		err = errors.Join(err, g.options.KillUnwaitedWorker(g.options.Worker))
	} else {
		g.workerPID = workerRef.PID()
		g.workerRef = &workerRef
		err = g.scope.TrackOwnerProcess(workerRef)
	}
	waitDone := make(chan error, 1)
	g.workerWait = waitDone
	worker, observed, waitCtx := g.options.Worker, g.workerRef, context.WithoutCancel(ctx)
	go func() {
		waitDone <- g.waitWorker(waitCtx, worker, observed)
	}()
	if err == nil {
		err = g.persistWorkerIdentity(context.WithoutCancel(ctx), workerRef, bootID)
	}
	if err == nil {
		return waitDone, nil
	}
	cleanupCtx, cancel := g.cleanupContext(ctx)
	stopErr := reader.Stop(cleanupCtx, g.codec)
	cancel()
	// The worker has not received its hello acknowledgement, so the retried
	// abort below ends it even when an earlier attempt failed.
	waitErr := g.awaitWorkerWaitUntilDone(context.WithoutCancel(ctx))
	waitRecordErr := errors.Join(g.persistWorkerWait(context.WithoutCancel(ctx)), g.workerWaitConflict)
	cleanupCtx, cancel = g.cleanupContext(ctx)
	defer cancel()
	recoveryErr := g.recoverWithCause(cleanupCtx, fmt.Errorf("record lifetime worker: %w", err))
	return nil, errors.Join(err, stopErr, waitErr, waitRecordErr, recoveryErr)
}

// waitWorker returns the worker's single Wait result. A Wait that failed
// before reaping the child proves nothing about its exit, so the observed
// worker is first proven absent by its exact identity: a recorded wait-error
// never closes a lifetime whose worker may still run. The proof is retried
// rather than skipped, retaining native authority until it succeeds.
func (g *Guardian) waitWorker(ctx context.Context, worker *exec.Cmd, observed *processidentity.ProcessRef) error {
	err := g.options.WaitWorker(worker)
	if err == nil || worker.ProcessState != nil || observed == nil {
		return err
	}
	backoff := guardianbackoff.Initial
	for g.options.AwaitWorkerAbsent(ctx, *observed) != nil {
		g.waitFinalizationRetry(ctx, backoff, g.options.WaitRecordRetry)
		backoff = guardianbackoff.Next(backoff)
	}
	return err
}

// abortUnacknowledgedWorker stops a started worker that never received its
// hello acknowledgement. Such a worker holds no launch authority, so ending it
// cannot lose governed work, while waiting for it could hold the owner lease
// and scope forever. Once the acknowledgement was attempted the worker may own
// launches, and only its own exit or the scope transitions may end it.
func (g *Guardian) abortUnacknowledgedWorker(ctx context.Context) error {
	if !g.workerAbortPending() {
		return nil
	}
	attemptCtx, cancel := g.cleanupContext(ctx)
	defer cancel()
	if err := g.options.AbortWorker(attemptCtx, *g.workerRef); err != nil {
		return fmt.Errorf("abort unacknowledged lifetime worker: %w", err)
	}
	g.workerAborted = true
	return nil
}

// workerAbortPending reports whether a started, observed worker without a
// hello acknowledgement still has to be aborted before its Wait.
func (g *Guardian) workerAbortPending() bool {
	return !g.helloReceived && !g.workerAborted && g.workerRef != nil && !g.workerWaitObserved
}

// persistWorkerIdentity retains native authority until the started worker's
// create-once identity is durably acknowledged. RecordLifetimeWorker supports
// exact replay, so retrying also resolves a write that committed before its
// durability barrier reported an error. The worker cannot receive its hello
// acknowledgement until this stage succeeds.
func (g *Guardian) persistWorkerIdentity(ctx context.Context, ref processidentity.ProcessRef, bootID string) error {
	backoff := guardianbackoff.Initial
	for {
		if err := g.recordWorker(ctx, ref, bootID); err == nil {
			return nil
		}
		g.waitFinalizationRetry(ctx, backoff, g.options.WaitRecordRetry)
		backoff = guardianbackoff.Next(backoff)
	}
}

// reportStageCleanup reports a write attempt's stage cleanup failure when it
// is observed. Retries of that create-once write may later succeed and drop
// the attempt's error, so the fault is reported here, not from the final
// outcome.
func (g *Guardian) reportStageCleanup(err error) {
	if errors.Is(err, task.ErrStageCleanup) {
		g.options.ReportStageCleanup(err)
	}
}

func (g *Guardian) recordWorker(ctx context.Context, ref processidentity.ProcessRef, bootID string) error {
	record, err := g.options.Records.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{
		PID:          ref.PID(),
		ProcessStart: ref.StartToken(),
		BootID:       bootID,
	})
	g.reportStageCleanup(err)
	if err != nil {
		return err
	}
	if record == nil || record.TaskID != g.options.TaskID || record.PID != ref.PID() || record.ProcessStart != ref.StartToken() {
		return fmt.Errorf("%w: worker writer returned invalid record", guardiansetup.ErrInvalid)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return fmt.Errorf("marshal lifetime worker record: %w", err)
	}
	g.workerPID = record.PID
	g.workerSHA256 = taskdigest.ComputeSHA256(data)
	return nil
}

// recordWorkerWait persists the managed-worker completion disposition. The
// candidate is frozen on first observation so retries cannot rewrite its
// timestamp or classification. A worker that never started has no process
// identity; a started worker requires its exact child Wait observation.
func (g *Guardian) recordWorkerWait(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if g.workerStarted && (!g.workerWaitObserved || g.workerPID <= 0) {
		return fmt.Errorf("%w: exact worker Wait is unavailable", guardiansetup.ErrInvalid)
	}
	g.freezeWorkerWaitFacts()
	record, err := g.options.Records.RecordLifetimeWorkerWaitContext(ctx, *g.workerWaitFacts)
	g.reportStageCleanup(err)
	if prooferr.DecisionIs(err, task.ErrLifetimeRecordConflict) && guardianwaitfact.Valid(record, g.options.RootID, g.options.TaskID) {
		// The durable winner already satisfies the completion disposition and
		// is never replaced. Closure follows that winner, so the guardian stops
		// retrying and reports the invariant fault once (#253).
		g.workerWaitRecorded = true
		g.workerWaitConflict = fmt.Errorf("lifetime worker Wait kept a different durable winner: %w", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("record lifetime worker Wait: %w", err)
	}
	if !guardianwaitfact.Matches(record, g.workerWaitFacts, g.options.RootID, g.options.TaskID) {
		return fmt.Errorf("%w: worker Wait writer returned invalid record", guardiansetup.ErrInvalid)
	}
	g.workerWaitRecorded = true
	return nil
}

// persistWorkerWait retains the lifetime owner and scope until the frozen,
// exact child Wait becomes durable. Once Wait has been consumed there is no
// second process owner that can reconstruct it, so a transient storage failure
// must delay release rather than turn queue state into substitute evidence.
func (g *Guardian) persistWorkerWait(ctx context.Context) error {
	backoff := guardianbackoff.Initial
	for {
		attemptCtx, cancel := g.cleanupContext(ctx)
		err := g.recordWorkerWait(attemptCtx)
		cancel()
		if err == nil {
			return nil
		}
		g.waitFinalizationRetry(ctx, backoff, g.options.WaitRecordRetry)
		backoff = guardianbackoff.Next(backoff)
	}
}

func (g *Guardian) freezeWorkerWaitFacts() {
	if g.workerWaitFacts != nil {
		return
	}
	if !g.workerStarted {
		g.workerWaitFacts = &lifetimefacts.LifetimeWorkerWaitFacts{
			Result:     lifetimerecord.LifetimeWorkerWaitNotStarted,
			ObservedAt: g.options.Now().UTC(),
		}
		return
	}
	result, exitCode := guardianwaitfact.Classify(g.options.Worker, g.workerWaitErr)
	g.workerWaitFacts = &lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: g.workerSHA256,
		ChildPID:     g.workerPID,
		Result:       result,
		ExitCode:     exitCode,
		ObservedAt:   g.options.Now().UTC(),
	}
}

func (g *Guardian) tryObserveWorkerWait() (bool, error) {
	if g.workerWaitObserved {
		return true, g.workerWaitErr
	}
	if g.workerWait == nil {
		return false, nil
	}
	select {
	case err := <-g.workerWait:
		g.workerWaitObserved = true
		g.workerWaitErr = err
		return true, err
	default:
		return false, nil
	}
}

func (g *Guardian) awaitWorkerWait(ctx context.Context) (bool, error) {
	if observed, err := g.tryObserveWorkerWait(); observed {
		return true, err
	}
	if g.workerWait == nil {
		return false, errors.New("task lifetime guardian: worker wait is unavailable")
	}
	select {
	case err := <-g.workerWait:
		g.workerWaitObserved = true
		g.workerWaitErr = err
		return true, err
	case <-ctx.Done():
		return false, fmt.Errorf("wait for lifetime worker exit: %w", ctx.Err())
	}
}
