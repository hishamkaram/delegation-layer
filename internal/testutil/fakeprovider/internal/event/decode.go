package event

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

type wireEvent struct {
	Type      *string `json:"type,omitempty"`
	TaskID    *string `json:"task_id,omitempty"`
	SessionID *string `json:"session_id,omitempty"`
	Text      *string `json:"text,omitempty"`
	Success   *bool   `json:"success,omitempty"`
}

type Event struct {
	Type      string
	TaskID    string
	SessionID string
	Text      string
	Success   bool
}

func Decode(frame []byte) (Event, error) {
	if len(frame) == 0 || !utf8.Valid(frame) {
		return Event{}, errors.New("invalid fixture frame bytes")
	}
	var wire wireEvent
	if err := controlrecord.DecodeStrict(frame, &wire); err != nil {
		return Event{}, err
	}
	if wire.Type == nil || wire.TaskID == nil {
		return Event{}, errors.New("fixture event is missing type or task_id")
	}
	result := Event{Type: *wire.Type, TaskID: *wire.TaskID}
	switch result.Type {
	case "session":
		return decodeSessionEvent(result, wire)
	case "answer_chunk":
		return decodeAnswerEvent(result, wire)
	case "result":
		return decodeResultEvent(result, wire)
	default:
		return Event{}, fmt.Errorf("unsupported fixture event type %q", result.Type)
	}
}

func decodeSessionEvent(result Event, wire wireEvent) (Event, error) {
	if wire.SessionID == nil || wire.Text != nil || wire.Success != nil {
		return Event{}, errors.New("invalid session event fields")
	}
	result.SessionID = *wire.SessionID
	return result, nil
}

func decodeAnswerEvent(result Event, wire wireEvent) (Event, error) {
	if wire.Text == nil || wire.SessionID != nil || wire.Success != nil {
		return Event{}, errors.New("invalid answer_chunk event fields")
	}
	result.Text = *wire.Text
	return result, nil
}

func decodeResultEvent(result Event, wire wireEvent) (Event, error) {
	if wire.SessionID == nil || wire.Success == nil || wire.Text != nil {
		return Event{}, errors.New("invalid result event fields")
	}
	result.SessionID, result.Success = *wire.SessionID, *wire.Success
	return result, nil
}
