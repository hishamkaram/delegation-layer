// Package alertrecord defines what a task folder keeps about question alerts.
// Every record is written once, by the task's runner. None of them holds a
// question's text, a path or provider output.
package alertrecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

// ErrClaimed means an alert was already attempted, so it is never sent again.
var ErrClaimed = prooferr.NewVerdict("question alert was already claimed")

// Channel is one independent way to reach a person.
type Channel string

const (
	Desktop Channel = "desktop"
	Command Channel = "command"
)

func Channels() []Channel { return []Channel{Desktop, Command} }

// State is what the attempt proved. No state proves that a person saw it.
type State string

const (
	// Accepted means the desktop or the person's command took the alert.
	Accepted    State = "accepted"
	Failed      State = "failed"
	TimedOut    State = "timed_out"
	Unavailable State = "unavailable"
	Uncertain   State = "uncertain"
)

// Question identifies one question by numbers Delegate gave it. The provider's
// own question ID may hold question text, so it is never recorded here.
type Question struct {
	// Ordinal counts questions over the whole task, from 1.
	Ordinal   int    `json:"ordinal"`
	RequestID string `json:"request_id"`
	// Number counts questions inside the request, from 1.
	Number int `json:"question"`
}

// Questions numbers the questions of one request, after asked earlier ones.
func Questions(request taskinteraction.InteractionRequest, asked int) []Question {
	questions := make([]Question, len(request.Questions))
	for i := range request.Questions {
		questions[i] = Question{Ordinal: asked + i + 1, RequestID: request.ID, Number: i + 1}
	}
	return questions
}

// Session freezes the channels a task uses, before its first alert.
type Session struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	Desktop       bool   `json:"desktop"`
	Command       bool   `json:"command"`
	// SettingUnreadable means the person's choice could not be read, so the
	// task sends nothing rather than guess.
	SettingUnreadable bool `json:"setting_unreadable,omitempty"`
}

func (s Session) Uses(channel Channel) bool {
	return channel == Desktop && s.Desktop || channel == Command && s.Command
}

func (s Session) Validate(rootID, taskID string) error {
	if err := validateBinding(s.SchemaVersion, s.RootID, s.TaskID, rootID, taskID); err != nil {
		return err
	}
	if s.SettingUnreadable && (s.Desktop || s.Command) {
		return errors.New("alert session uses a channel without a readable setting")
	}
	return nil
}

// Attempt is one claim, or one result when State is set. The claim exists
// before anything is sent.
type Attempt struct {
	SchemaVersion int      `json:"schema_version"`
	RootID        string   `json:"root_id"`
	TaskID        string   `json:"task_id"`
	Question      Question `json:"question"`
	Channel       Channel  `json:"channel"`
	State         State    `json:"state,omitempty"`
	At            string   `json:"at"`
}

func (a Attempt) Validate(rootID, taskID string) error {
	if err := validateBinding(a.SchemaVersion, a.RootID, a.TaskID, rootID, taskID); err != nil {
		return err
	}
	if a.Question.Ordinal < 1 || a.Question.Number < 1 || a.Question.Number > a.Question.Ordinal {
		return errors.New("invalid alert question number")
	}
	if err := recordid.ValidateTaskID(a.Question.RequestID); err != nil {
		return fmt.Errorf("alert request ID: %w", err)
	}
	if a.Channel != Desktop && a.Channel != Command {
		return errors.New("invalid alert channel")
	}
	switch a.State {
	case "", Accepted, Failed, TimedOut, Unavailable, Uncertain:
	default:
		return errors.New("invalid alert state")
	}
	return recordtime.Validate(a.At)
}

// Name is the record's file name. A claim and its result never share one.
func (a Attempt) Name() string {
	kind := "claim"
	if a.State != "" {
		kind = "result"
	}
	return fmt.Sprintf("%06d-%s-%s.json", a.Question.Ordinal, a.Channel, kind)
}

func validateBinding(version int, recordedRoot, recordedTask, rootID, taskID string) error {
	if version != task.SchemaVersion || recordedRoot != rootID || recordedTask != taskID {
		return recordfault.ErrIdentityMismatch
	}
	return nil
}

// Saved is everything recorded about one question.
type Saved struct {
	Question Question
	// Waiting means the question has no answer yet.
	Waiting bool
	Claimed map[Channel]bool
	Results map[Channel]State
}

// History is what a task folder holds. Session is nil when the runner wrote
// none, and Questions keeps only the newest ones.
type History struct {
	Session   *Session
	Questions []Saved
	Omitted   int
}
