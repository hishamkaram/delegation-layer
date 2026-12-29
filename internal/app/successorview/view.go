// Package successorview shows which tasks continued an observed task.
package successorview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/successors"
)

// maxListed bounds each list, so this secondary view stays small beside the
// task's own result. The JSON writer drops the view when it still does not fit.
const maxListed = 100

// Reasons a task stays unverified.
const (
	reasonPruned     = "pruned"
	reasonUnreadable = "unreadable"
)

// Lookup failures. The cause itself goes to the diagnostic channel.
const (
	errorConversationUnreadable = "conversation_unreadable"
	errorClaimsUnreadable       = "session_claims_unreadable"
)

// Response is absent when no other task is known to have continued the task,
// when a full response has no room for it, and for every caller except local
// status and collect.
// Both lists run from the oldest claim to the newest.
type Response struct {
	TaskIDs    []string     `json:"task_ids"`
	Unverified []Unverified `json:"unverified,omitempty"`
	// Truncated reports that older entries were left out.
	Truncated bool `json:"truncated,omitempty"`
	// Error reports that the lookup failed, so the lists say nothing.
	Error string `json:"error,omitempty"`
}

// Unverified used the same conversation, but its saved request is gone or
// unreadable, so it may be a continuation.
type Unverified struct {
	TaskID string `json:"task_id"`
	Reason string `json:"reason"`
}

// Observe looks only at the tasks that claimed this task's conversation. It
// takes no lock and writes nothing. A failed lookup is part of the response;
// the returned error is only the caller's own interruption.
func Observe(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, report func(error)) (*Response, error) {
	request, err := td.RecordedRequest()
	if err != nil {
		// The command itself reports a task that cannot be read.
		return nil, ctx.Err()
	}
	session, _, err := sessionref.ResolveContinuationSession(td, request)
	if errors.Is(err, sessionref.ErrPredecessorSessionAbsent) {
		return nil, ctx.Err()
	}
	if err != nil {
		return failed(ctx, report, errorConversationUnreadable, err)
	}
	claimants, err := td.SessionClaimantsContext(ctx, session.Provider, session.ConversationID)
	if err != nil {
		return failed(ctx, report, errorClaimsUnreadable, err)
	}
	found, err := successors.Find(ctx, store, request, claimants)
	if err != nil {
		return nil, err
	}
	return project(found, report), nil
}

func failed(ctx context.Context, report func(error), code string, cause error) (*Response, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	observationdiag.Report(report, fmt.Errorf("delegate: continuing task lookup: %s: %w", code, cause))
	return &Response{TaskIDs: []string{}, Error: code}, nil
}

func project(found successors.Successors, report func(error)) *Response {
	if len(found.TaskIDs) == 0 && len(found.Unverified) == 0 {
		return nil
	}
	response := &Response{TaskIDs: append([]string{}, newest(found.TaskIDs)...)}
	for _, candidate := range newest(found.Unverified) {
		reason := reasonPruned
		if !taskretirement.PrunedOnly(candidate.Cause) {
			reason = reasonUnreadable
			observationdiag.Report(report, fmt.Errorf("delegate: continuing task lookup: task %s: %w", candidate.TaskID, candidate.Cause))
		}
		response.Unverified = append(response.Unverified, Unverified{TaskID: candidate.TaskID, Reason: reason})
	}
	response.Truncated = len(found.TaskIDs) > maxListed || len(found.Unverified) > maxListed
	return response
}

func newest[T any](entries []T) []T {
	return entries[max(0, len(entries)-maxListed):]
}

// WriteHuman prints one line per known or possible continuation.
func WriteHuman(output *strings.Builder, response *Response) {
	if response == nil {
		return
	}
	for _, id := range response.TaskIDs {
		fmt.Fprintf(output, "continued_by task=%s\n", id)
	}
	for _, candidate := range response.Unverified {
		fmt.Fprintf(output, "continued_by unverified_task=%s reason=%s\n", candidate.TaskID, candidate.Reason)
	}
	if response.Truncated {
		output.WriteString("continued_by truncated=true\n")
	}
	if response.Error != "" {
		fmt.Fprintf(output, "continued_by error=%s\n", response.Error)
	}
}
