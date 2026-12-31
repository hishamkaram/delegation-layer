// Package pending tracks the ACP questions a provider still waits on. It owns
// two rules: each request gets one response, and each ends exactly once.
package pending

import (
	"encoding/json"
	"fmt"
	"strconv"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Limit bounds the questions one turn can have open together.
const Limit = 64

// Requests holds the open questions of one turn, each with the form F that its
// answer is checked against. Its zero value is empty and ready.
type Requests[F any] struct {
	open map[string]*request[F]
}

type request[F any] struct {
	native json.RawMessage
	form   F
	// messageID reserves the one response once it is encoded.
	messageID string
	// ended is set when the provider withdrew the request before its reserved
	// response was written.
	ended bool
}

// Open starts tracking a request under its native JSON-RPC ID and returns the ID
// that Delegate shows for it. A provider may use the ID of an answered request
// again before the writer reports that answer. The events then end the earlier
// request, and they come before the new one.
func (r *Requests[F]) Open(native json.RawMessage, form F) (id string, ended []taskinteraction.InteractionEvent, err error) {
	id = publicID(native)
	earlier, exists := r.open[id]
	switch {
	case exists && earlier.messageID == "":
		return "", nil, fmt.Errorf("%w: the provider asked twice under one request ID", taskinteraction.ErrInteractionConflict)
	case exists && !earlier.ended:
		ended = resolved(id)
	case !exists && len(r.open) >= Limit:
		return "", nil, fmt.Errorf("%w: more than %d questions wait at once", taskinteraction.ErrInteractionConflict, Limit)
	}
	if r.open == nil {
		r.open = map[string]*request[F]{}
	}
	r.open[id] = &request[F]{native: native, form: form}
	return id, ended, nil
}

// Answer encodes the only response to a request and reserves it for messageID.
// A failed encoding leaves the request open.
func (r *Requests[F]) Answer(id, messageID string, encode func(native json.RawMessage, form F) ([]byte, error)) ([]byte, error) {
	waiting, exists := r.open[id]
	if !exists || waiting.messageID != "" {
		return nil, taskinteraction.ErrInteractionRequest
	}
	frame, err := encode(waiting.native, waiting.form)
	if err != nil {
		return nil, err
	}
	waiting.messageID = messageID
	return frame, nil
}

// Written ends the request that a fully written message answered. ACP never
// confirms an answer, so this is the last thing known about it.
func (r *Requests[F]) Written(messageID string) []taskinteraction.InteractionEvent {
	for id, answered := range r.open {
		if answered.messageID != messageID {
			continue
		}
		delete(r.open, id)
		if answered.ended {
			return nil
		}
		return resolved(id)
	}
	return nil
}

// Withdraw ends a request that the provider cancelled. respond is false when a
// response is already reserved, or when no such request is open.
func (r *Requests[F]) Withdraw(native json.RawMessage) (events []taskinteraction.InteractionEvent, respond bool) {
	id := publicID(native)
	withdrawn, exists := r.open[id]
	if !exists || withdrawn.ended {
		return nil, false
	}
	if withdrawn.messageID == "" {
		delete(r.open, id)
		return resolved(id), true
	}
	withdrawn.ended = true
	return resolved(id), false
}

func resolved(id string) []taskinteraction.InteractionEvent {
	return []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}
}

// publicID is the same for every JSON spelling of one string or integer ID. A
// string never shares it with an integer.
func publicID(native json.RawMessage) string {
	if number, err := strconv.ParseInt(string(native), 10, 64); err == nil {
		native = strconv.AppendInt(nil, number, 10)
	}
	var text string
	if json.Unmarshal(native, &text) == nil {
		if plain, err := json.Marshal(text); err == nil {
			native = plain
		}
	}
	return taskdigest.ComputeSHA256(native)[:32]
}
