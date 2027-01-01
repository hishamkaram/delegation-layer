package attach

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach/ending"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentoffer"
)

// settle finishes the watch if nothing can overturn the decision. Otherwise the
// watch goes on. Two kinds of writers can still add to a closed task's output
// and messages: its runner, which holds the task, and callers whose message was
// accepted before the closure, which hold its journal. Once both let go, a
// second look sees everything that will ever come. Collecting can still publish
// a result; then the second look differs, or a sealed task asks for it.
func (s *session) settle(ctx context.Context, decision ending.Decision) (exit int, ended bool, err error) {
	if decision.NeedsRelease() {
		// These decisions prove that a runner had the task, also when it never
		// launched the provider, so this cannot get in the way of one starting.
		released, releaseErr := s.store.ReadTaskRunnerReleased(ctx, s.request.TaskID)
		if releaseErr != nil || !released {
			return 0, false, releaseErr
		}
		if s.request.RequestedConfig.Interactive {
			complete, completeErr := s.journal.follower.Complete(ctx)
			if completeErr != nil || !complete {
				return 0, false, completeErr
			}
		}
	}
	observed, err := s.observe(ctx)
	if err != nil {
		return 0, false, err
	}
	if ending.Decide(observed) != decision {
		return 0, false, nil
	}
	s.journal.read(ctx)
	// Nobody saves a message any more, so nothing holds stdout back.
	size, err := s.observeStdout(ctx)
	if _, err = s.deliver(ctx, horizon{size: size, err: err}, true); err != nil {
		return 0, false, err
	}
	if err = s.requireWhole(ctx, observed.Evidence.Inspection); err != nil {
		return 0, false, err
	}
	if decision == ending.Uncollected {
		return 0, false, &StoppedError{CollectRequired: true, State: observed.State}
	}
	var outcome *taskoutcome.OutcomeRecord
	if decision == ending.Published {
		if outcome, err = s.sendResult(ctx, observed.Evidence.Inspection.Outcome.Verdict); err != nil {
			return 0, false, err
		}
	}
	exit, err = s.sendEnd(ctx, observed.State, outcome)
	return exit, true, err
}

// requireWhole refuses an end when records are missing that the task's other
// records prove. No later record will report such a loss.
func (s *session) requireWhole(ctx context.Context, proven *taskfacts.TaskInspection) error {
	if s.request.RequestedConfig.Interactive {
		skipped, err := s.journal.follower.Skipped(ctx)
		if err != nil {
			return err
		}
		if skipped || proven.SealExists && !s.journal.follower.Closed() {
			return fmt.Errorf("%w: the task's interaction records are incomplete", task.ErrEvidenceFault)
		}
	}
	// The runner creates both streams before it records the launch.
	for _, followed := range s.streams {
		if proven.StartExists && followed.file == nil {
			return fmt.Errorf("%w: the task's %s is missing", task.ErrEvidenceFault, followed.name)
		}
	}
	return nil
}

// sendResult checks the published result against the sealed output and sends
// an accepted one. A rejected result is named by its diagnostics only.
func (s *session) sendResult(ctx context.Context, verdict string) (*taskoutcome.OutcomeRecord, error) {
	if verdict != task.VerdictCommitted {
		evidence, err := s.store.ReadTaskEvidence(ctx, s.request.TaskID)
		if err != nil {
			return nil, err
		}
		return evidence.Inspection.Outcome, nil
	}
	outcome, err := s.store.ReadCommittedResultOutcomeContext(ctx, s.request.TaskID)
	if err != nil {
		return nil, err
	}
	return outcome, s.sendPayload(ctx, outcome.Payload)
}

func (s *session) sendPayload(ctx context.Context, descriptor taskpayload.PayloadDescriptor) (resultErr error) {
	file, err := s.store.OpenTaskPayload(ctx, s.request.TaskID, descriptor)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	if err = resultread.Verify(ctx, file, descriptor); err != nil {
		return err
	}
	if s.cursor.Result > descriptor.Length {
		return fmt.Errorf("%w: the result is shorter than what was already sent", task.ErrEvidenceFault)
	}
	for s.cursor.Result < descriptor.Length {
		offset := s.cursor.Result
		data := make([]byte, min(record.MaxDataBytes, descriptor.Length-offset))
		if _, err = file.ReadAt(data, offset); err != nil {
			return err
		}
		s.cursor.Result += int64(len(data))
		if err = s.send(record.Record{Type: record.TypeResult, Result: &record.Result{Offset: offset, Data: data}}); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) sendEnd(ctx context.Context, state activity.State, outcome *taskoutcome.OutcomeRecord) (int, error) {
	exit, end := 0, record.End{Activity: state}
	if outcome != nil {
		end.Verdict, end.Diagnostics = outcome.Verdict, outcome.Diagnostics
		if outcome.Verdict == task.VerdictCommitted {
			end.ResultBytes, end.ResultSHA256 = outcome.Payload.Length, outcome.Payload.SHA256
		} else {
			exit = ExitRejected
		}
	}
	interaction, err := s.journal.follower.State(ctx)
	if err != nil {
		return 0, err
	}
	if interaction != nil {
		end.Unanswered = interaction.UnansweredRequests
		for _, delivery := range interaction.Deliveries {
			switch {
			case delivery.Unconfirmed():
				end.Unconfirmed = append(end.Unconfirmed, delivery)
			case delivery.State != "acknowledged":
				end.Undelivered = append(end.Undelivered, delivery)
			}
		}
	}
	if err = s.awaitRelease(ctx); err != nil {
		return 0, err
	}
	evidence, err := s.store.ReportTaskEvidence(ctx, s.request.TaskID)
	if err != nil {
		return 0, err
	}
	if err = s.fillContinuation(ctx, evidence, &end); err != nil {
		return 0, err
	}
	if err = s.answerWaiting(ctx); err != nil {
		return 0, err
	}
	s.cursor.Ended = &exit
	return exit, s.send(record.Record{Type: record.TypeEnd, End: &end})
}

// awaitRelease waits until the runner lets go of the task, because a task can
// be continued only after that. A runner that takes longer is reported as is.
func (s *session) awaitRelease(ctx context.Context) error {
	deadline := time.Now().Add(releaseLimit)
	for {
		released, err := s.store.ReadTaskRunnerReleased(ctx, s.request.TaskID)
		if err != nil || released || !time.Now().Before(deadline) {
			return err
		}
		if err = wait(ctx, shortestPause); err != nil {
			return err
		}
	}
}

func (s *session) fillContinuation(ctx context.Context, evidence taskfacts.TaskEvidence, end *record.End) error {
	records, err := s.store.ReadTaskReadRecords(ctx, s.request.TaskID)
	if err != nil {
		return err
	}
	end.Continuation, err = currentoffer.Read(ctx, s.store, records, evidence, s.catalog)
	return err
}
