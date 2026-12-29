// Package notice words one question alert. It takes only IDs, a provider name
// and a deadline, so a question's text, a path or output cannot reach an alert.
package notice

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	schemaVersion = 1
	kind          = "question_waiting"
	// Title is the same for every alert.
	Title = "A Delegate task is waiting for you"
)

// Notice is one question that waits for a person.
type Notice struct {
	taskID   string
	provider string
	question alertrecord.Question
	deadline time.Time
}

// New refuses anything that is not a Delegate-made ID or a known provider name.
// A zero deadline means the task has no time limit.
func New(taskID, provider string, question alertrecord.Question, deadline time.Time) (Notice, error) {
	for _, id := range []string{taskID, question.RequestID} {
		if err := recordid.ValidateTaskID(id); err != nil {
			return Notice{}, fmt.Errorf("question alert identity: %w", err)
		}
	}
	if err := config.ValidateProvider(provider); err != nil {
		return Notice{}, fmt.Errorf("question alert provider: %w", err)
	}
	return Notice{taskID: taskID, provider: provider, question: question, deadline: deadline}, nil
}

// Body is the text a desktop shows, with the deadline in the person's zone.
func (n Notice) Body(zone *time.Location) string {
	limit := "No time limit."
	if !n.deadline.IsZero() {
		limit = "Answer before " + n.deadline.In(zone).Format("2006-01-02 15:04 MST") + "."
	}
	return fmt.Sprintf("%s asked a question. %s\nTask %s\nQuestion %d of request %s", n.provider, limit, n.taskID, n.question.Number, n.question.RequestID)
}

// JSON is the standard input of the person's own command.
func (n Notice) JSON() ([]byte, error) {
	deadline := ""
	if !n.deadline.IsZero() {
		deadline = n.deadline.UTC().Format(time.RFC3339)
	}
	return json.Marshal(struct {
		SchemaVersion int    `json:"schema_version"`
		Kind          string `json:"kind"`
		Message       string `json:"message"`
		TaskID        string `json:"task_id"`
		RequestID     string `json:"request_id"`
		Question      int    `json:"question"`
		Provider      string `json:"provider"`
		Deadline      string `json:"deadline,omitempty"`
	}{schemaVersion, kind, Title, n.taskID, n.question.RequestID, n.question.Number, n.provider, deadline})
}
