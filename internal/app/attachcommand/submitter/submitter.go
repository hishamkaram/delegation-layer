// Package submitter saves the messages of a watcher as the reply and steer
// commands do, and describes each answer.
package submitter

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/askedquestion"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// Submitter names the one task that takes the messages. Like the commands, it
// holds the store open only while it saves one.
type Submitter struct {
	Root     string
	Registry predicate.Registry
	// Pin is the root that is watched, so a replaced root takes no message.
	Pin    taskdir.RootPin
	TaskID string
}

func (s Submitter) Submit(ctx context.Context, line input.Line) record.Submission {
	answer := record.Submission{Line: line.Number, MessageID: line.Message.ID}
	if line.Err != nil {
		answer.Error = &record.Error{Code: string(taskread.InvalidRequest), ReasonCode: string(line.Err.Reason), Stage: "input", NextAction: "correct_request", Message: line.Err.Error()}
		return answer
	}
	receipt, err := s.save(ctx, line)
	if err != nil {
		failure := taskread.Classify("observe", err)
		answer.Error = &record.Error{Code: string(failure.Code), ReasonCode: failure.ReasonCode, Stage: failure.Stage, NextAction: failure.NextAction, WinnerMessageID: failure.WinnerMessageID, Message: err.Error()}
		return answer
	}
	answer.Delivery, answer.Diagnostics = &receipt.Delivery, interactionview.Diagnostics(receipt)
	return answer
}

func (s Submitter) save(ctx context.Context, line input.Line) (receipt taskdir.InteractionReceipt, resultErr error) {
	store, err := storeaccess.Open(ctx, s.Root, func() predicate.Registry { return s.Registry }, &s.Pin, false)
	if err != nil {
		return receipt, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	// A task retired meanwhile is reported as pruned.
	defer func() { resultErr = tasktarget.Classify(ctx, store, s.TaskID, resultErr) }()
	td, err := store.OpenTask(s.TaskID)
	if err != nil {
		return receipt, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	return td.SubmitInteractionContext(ctx, line.Message, askedquestion.Check(line.QuestionSequence))
}
