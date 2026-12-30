// Package cursor says where a watcher of one task stopped, so that a later
// watch continues with the next record. Callers treat its text as opaque.
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	version       = 1
	maxBytes      = 4096
	maxNameLength = 128
)

// ErrInvalid means that a cursor is damaged or belongs to another watch.
var ErrInvalid = errors.New("invalid attach cursor")

// Position is the next unread place in one output stream. Object is empty
// until the stream exists. Sent counts the records already sent from the line
// that starts at Offset.
type Position struct {
	Object string `json:"object,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Sent   int    `json:"sent,omitempty"`
}

// Omitted counts skipped bytes that were not reported yet.
type Omitted struct {
	Stdout int64 `json:"stdout,omitempty"`
	Stderr int64 `json:"stderr,omitempty"`
}

// Cursor is complete from the first record on: every starting place is chosen
// before anything is sent, so output that grows between two watches is never
// skipped silently.
type Cursor struct {
	Version   int    `json:"version"`
	RootID    string `json:"root_id"`
	TaskID    string `json:"task_id"`
	Converter string `json:"converter,omitempty"`
	Native    bool   `json:"native,omitempty"`

	Journal      uint64   `json:"journal,omitempty"`
	Omitted      Omitted  `json:"omitted,omitzero"`
	Output       Position `json:"output,omitzero"`
	NativeStdout Position `json:"native_stdout,omitzero"`
	NativeStderr Position `json:"native_stderr,omitzero"`
	Result       int64    `json:"result,omitempty"`
	// Ended is the exit status of a watch that already sent its last record.
	Ended *int `json:"ended,omitempty"`
}

// New starts a watch. Converter is empty when the provider has none.
func New(rootID, taskID, converter string, native bool) Cursor {
	return Cursor{Version: version, RootID: rootID, TaskID: taskID, Converter: converter, Native: native}
}

func (c Cursor) Encode() (string, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// Resume reads a cursor for the watch that New would start with the same values.
func Resume(text string, started Cursor) (Cursor, error) {
	resumed, err := parse(text)
	if err != nil {
		return Cursor{}, err
	}
	switch {
	case resumed.RootID != started.RootID || resumed.TaskID != started.TaskID:
		return Cursor{}, fmt.Errorf("%w: it belongs to another task", ErrInvalid)
	case resumed.Native != started.Native:
		return Cursor{}, fmt.Errorf("%w: --native must be the same as before", ErrInvalid)
	case resumed.Converter != started.Converter:
		return Cursor{}, fmt.Errorf("%w: this release shows the output differently; attach without --after", ErrInvalid)
	}
	return resumed, nil
}

func parse(text string) (Cursor, error) {
	var parsed Cursor
	if len(text) > maxBytes {
		return parsed, ErrInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return parsed, ErrInvalid
	}
	if err = controlrecord.DecodeStrict(data, &parsed); err != nil {
		return parsed, ErrInvalid
	}
	valid := parsed.Version == version && recordid.ValidateRootID(parsed.RootID) == nil && recordid.ValidateTaskID(parsed.TaskID) == nil &&
		len(parsed.Converter) <= maxNameLength && parsed.Result >= 0 && parsed.Omitted.Stdout >= 0 && parsed.Omitted.Stderr >= 0
	for _, position := range []Position{parsed.Output, parsed.NativeStdout, parsed.NativeStderr} {
		valid = valid && position.valid()
	}
	if !valid {
		return parsed, ErrInvalid
	}
	return parsed, nil
}

func (p Position) valid() bool {
	if p.Object == "" {
		return p == Position{}
	}
	return taskdigest.ValidateSHA256(p.Object) == nil && p.Sent >= 0 && p.Offset >= 0 && p.Offset <= p.Size
}
