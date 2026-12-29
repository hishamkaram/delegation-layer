package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
)

const (
	alertsDirectory = "alerts"
	alertSession    = "session.json"
	// shownAlertQuestions bounds what one report reads and returns.
	shownAlertQuestions = 16
)

// BeginAlerts records which channels this task uses. Only its runner may.
func (td *TaskDir) BeginAlerts(ctx context.Context, session alertrecord.Session) error {
	session.SchemaVersion, session.RootID, session.TaskID = task.SchemaVersion, td.store.RootID, td.TaskID
	if err := session.Validate(td.store.RootID, td.TaskID); err != nil {
		return err
	}
	if err := td.unsealedRunner(); err != nil {
		return err
	}
	if err := td.store.mkdirContext(ctx, filepath.Join(td.Dir, alertsDirectory), td.store.faultInjector); err != nil {
		return err
	}
	return td.recordAlert(ctx, alertSession, session)
}

// ClaimAlert must succeed before anything is sent. ErrClaimed, like any other
// error, means that this alert must not be sent.
func (td *TaskDir) ClaimAlert(ctx context.Context, question alertrecord.Question, channel alertrecord.Channel, at time.Time) error {
	return td.recordAttempt(ctx, alertrecord.Attempt{Question: question, Channel: channel}, at)
}

// FinishAlert records what a claimed alert proved.
func (td *TaskDir) FinishAlert(ctx context.Context, question alertrecord.Question, channel alertrecord.Channel, state alertrecord.State, at time.Time) error {
	if state == "" {
		return task.ErrEvidenceFault
	}
	return td.recordAttempt(ctx, alertrecord.Attempt{Question: question, Channel: channel, State: state}, at)
}

func (td *TaskDir) recordAttempt(ctx context.Context, attempt alertrecord.Attempt, at time.Time) error {
	attempt.SchemaVersion, attempt.RootID, attempt.TaskID = task.SchemaVersion, td.store.RootID, td.TaskID
	attempt.At = at.UTC().Format(time.RFC3339Nano)
	if err := attempt.Validate(td.store.RootID, td.TaskID); err != nil {
		return err
	}
	if err := td.unsealedRunner(); err != nil {
		return err
	}
	return td.recordAlert(ctx, attempt.Name(), attempt)
}

func (td *TaskDir) unsealedRunner() error {
	owned, err := td.ownedRunner()
	if err != nil {
		return err
	}
	defer owned.mu.Unlock()
	if owned.sealed || owned.poisoned != nil {
		return task.ErrEvidenceFault
	}
	return nil
}

func (td *TaskDir) recordAlert(ctx context.Context, name string, record any) error {
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	_, cleanup, err := td.store.stageReaderContext(ctx, filepath.Join(td.Dir, alertsDirectory), name, bytes.NewReader(data), td.store.faultInjector)
	if stageoutcome.Collision(err) {
		err = alertrecord.ErrClaimed
	}
	return errors.Join(err, cleanup)
}

// ReadTaskAlerts reads what a task recorded about its question alerts. It
// returns nil for a task that cannot ask questions.
func (r *ReadOnlyStore) ReadTaskAlerts(ctx context.Context, id string) (history *alertrecord.History, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		request, err := td.RecordedRequest()
		if err != nil || !request.RequestedConfig.Interactive {
			return err
		}
		history, err = td.alertHistory()
		return err
	})
	if resultErr != nil {
		return nil, resultErr
	}
	return history, nil
}

func (td *TaskDir) alertHistory() (*alertrecord.History, error) {
	history := &alertrecord.History{}
	session := &alertrecord.Session{}
	switch err := td.readAlert(alertSession, session); {
	case err == nil:
		if err = session.Validate(td.store.RootID, td.TaskID); err != nil {
			return nil, err
		}
		history.Session = session
	case !task.RecordAbsent(err):
		return nil, err
	}
	events, state, err := td.interactionRecords()
	if err != nil {
		return nil, err
	}
	asked := askedQuestions(events)
	history.Omitted = max(0, len(asked)-shownAlertQuestions)
	for _, question := range asked[history.Omitted:] {
		saved := alertrecord.Saved{Question: question, Claimed: map[alertrecord.Channel]bool{}, Results: map[alertrecord.Channel]alertrecord.State{}}
		saved.Waiting = !state.Closed && slices.ContainsFunc(state.PendingRequests, func(pending taskinteraction.InteractionRequest) bool { return pending.ID == question.RequestID })
		for _, channel := range alertrecord.Channels() {
			if err = td.readAttempt(&saved, channel); err != nil {
				return nil, err
			}
		}
		history.Questions = append(history.Questions, saved)
	}
	return history, nil
}

func askedQuestions(events []taskinteraction.InteractionEvent) []alertrecord.Question {
	var asked []alertrecord.Question
	for _, event := range events {
		if event.Kind == "request" && event.Request != nil {
			asked = append(asked, alertrecord.Questions(*event.Request, len(asked))...)
		}
	}
	return asked
}

// readAttempt reads the result first: the runner writes it last, so a claim
// read afterwards can never be missing for a result that exists.
func (td *TaskDir) readAttempt(saved *alertrecord.Saved, channel alertrecord.Channel) error {
	for _, expected := range []alertrecord.Attempt{{State: alertrecord.Accepted}, {}} {
		expected.Question, expected.Channel = saved.Question, channel
		var recorded alertrecord.Attempt
		err := td.readAlert(expected.Name(), &recorded)
		if task.RecordAbsent(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err = recorded.Validate(td.store.RootID, td.TaskID); err != nil {
			return err
		}
		if recorded.Name() != expected.Name() || recorded.Question != saved.Question {
			return recordfault.ErrIdentityMismatch
		}
		if recorded.State == "" {
			saved.Claimed[channel] = true
		} else {
			saved.Results[channel] = recorded.State
		}
	}
	if saved.Results[channel] != "" && !saved.Claimed[channel] {
		return task.ErrEvidenceFault
	}
	return nil
}

func (td *TaskDir) readAlert(name string, record any) error {
	return td.store.readRecord(filepath.Join(td.Dir, alertsDirectory, name), record)
}
