// Package submitter saves the messages of a watcher as the reply and steer
// commands do, and describes each answer.
package submitter

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/pinned"
	"github.com/hishamkaram/delegation-layer/internal/app/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/askedquestion"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type Submitter struct{ Task pinned.Task }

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

func (s Submitter) save(ctx context.Context, line input.Line) (receipt taskdir.InteractionReceipt, err error) {
	err = s.Task.Change(ctx, func(td *taskdir.TaskDir) error {
		receipt, err = td.SubmitInteractionContext(ctx, line.Message, askedquestion.Check(line.QuestionSequence))
		return err
	})
	return receipt, err
}
