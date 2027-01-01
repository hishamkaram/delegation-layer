// Package record is the public form of what a watcher of one task receives.
package record

import (
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
)

const (
	SchemaVersion = 1
	// MaxBytes bounds one encoded record with its newline.
	MaxBytes = 1 << 20
	// MaxDataBytes bounds the decoded bytes of one Native or Result.
	MaxDataBytes = 64 << 10
)

// Type names the only other field that is set. Its values are public.
type Type string

const (
	TypeState      Type = "state"
	TypeQuestion   Type = "question"
	TypeMessage    Type = "message"
	TypeDelivery   Type = "delivery"
	TypeSubmission Type = "submission"
	TypeOmitted    Type = "omitted"
	TypeOutput     Type = "output"
	TypeNative     Type = "native"
	TypeResult     Type = "result"
	TypeEnd        Type = "end"
	TypeError      Type = "error"
)

// Record is one line. A watch that starts again after Cursor continues with
// the next record. The interaction journal, the common output, native stdout and
// native stderr each keep their own order. A question, message or delivery with
// StdoutBytes also comes after the stdout lines that end within so many bytes,
// and before the later ones. There is no other order between them.
type Record struct {
	SchemaVersion int    `json:"schema_version"`
	Type          Type   `json:"type"`
	TaskID        string `json:"task_id"`
	Cursor        string `json:"cursor,omitempty"`

	State      *State          `json:"state,omitempty"`
	Question   *Question       `json:"question,omitempty"`
	Message    *Message        `json:"message,omitempty"`
	Delivery   *Delivery       `json:"delivery,omitempty"`
	Submission *Submission     `json:"submission,omitempty"`
	Omitted    *Omitted        `json:"omitted,omitempty"`
	Output     *display.Output `json:"output,omitempty"`
	Native     *Native         `json:"native,omitempty"`
	Result     *Result         `json:"result,omitempty"`
	End        *End            `json:"end,omitempty"`
	Error      *Error          `json:"error,omitempty"`
}

// OutputForm says whether this release can show the provider's output in the
// common form. Its values are public.
type OutputForm string

const (
	Common     OutputForm = "common"
	NativeOnly OutputForm = "native_only"
)

// State is what is true now, not history. It is sent first and again whenever
// it changes.
type State struct {
	Activity activity.State `json:"activity"`
	Accepts  []string       `json:"accepts"`
	// Unavailable says why a task that has not ended takes no reply or steer.
	Unavailable map[string]taskinteraction.UnavailableReason `json:"unavailable,omitempty"`
	Questions   []taskinteraction.InteractionRequest         `json:"questions"`
	Output      OutputForm                                   `json:"output"`
	// OutputHint says how to see output that has no common form.
	OutputHint string `json:"output_hint,omitempty"`
}

// Question identifies a question by its sequence; a provider can use the same
// request ID again.
type Question struct {
	Sequence    uint64 `json:"sequence"`
	StdoutBytes *int64 `json:"stdout_bytes,omitempty"`
	taskinteraction.InteractionRequest
}

type Message struct {
	Sequence    uint64 `json:"sequence"`
	StdoutBytes *int64 `json:"stdout_bytes,omitempty"`
	taskinteraction.InteractionMessage
}

type Delivery struct {
	Sequence    uint64 `json:"sequence"`
	StdoutBytes *int64 `json:"stdout_bytes,omitempty"`
	taskinteraction.InteractionDelivery
}

// Submission answers one line of this watch's input. It is not saved and never
// sent again; an accepted message is also a Message. Either Delivery is set, or
// Error says why the line was refused or which fault left its result open. The
// watch goes on after both.
type Submission struct {
	Line        uint64                               `json:"line"`
	MessageID   string                               `json:"message_id,omitempty"`
	Delivery    *taskinteraction.InteractionDelivery `json:"delivery,omitempty"`
	Diagnostics []taskdiagnostic.OutputDiagnostic    `json:"diagnostics,omitempty"`
	Error       *Error                               `json:"error,omitempty"`
}

// Omitted counts earlier output bytes that a watch skipped when it started.
type Omitted struct {
	StdoutBytes int64 `json:"stdout_bytes,omitempty"`
	StderrBytes int64 `json:"stderr_bytes,omitempty"`
}

// Native is one line of provider output as captured, or a piece of a long one.
type Native struct {
	Stream  string `json:"stream"`
	Offset  int64  `json:"offset"`
	Data    []byte `json:"data_base64"`
	LineEnd bool   `json:"line_end"`
}

// Result is one piece of the final result, verified before its first piece.
type Result struct {
	Offset int64  `json:"offset"`
	Data   []byte `json:"data_base64"`
}

// End is the last record of a task that is proven to have ended.
type End struct {
	Activity     activity.State                       `json:"activity"`
	Verdict      string                               `json:"verdict,omitempty"`
	ResultBytes  int64                                `json:"result_bytes,omitempty"`
	ResultSHA256 string                               `json:"result_sha256,omitempty"`
	Diagnostics  []taskdiagnostic.OutputDiagnostic    `json:"diagnostics,omitempty"`
	Unanswered   []taskinteraction.InteractionRequest `json:"unanswered,omitempty"`
	// Unconfirmed messages may have arrived, so nobody should send them again.
	Unconfirmed []taskinteraction.InteractionDelivery `json:"unconfirmed,omitempty"`
	// Undelivered messages were refused or never sent.
	Undelivered  []taskinteraction.InteractionDelivery `json:"undelivered,omitempty"`
	Continuation *currentview.CurrentContinuation      `json:"continuation,omitempty"`
}

// CollectRequired is the code of a watch that stopped because `delegate collect`
// has to save the result.
const CollectRequired = "collect_required"

// Error says why a watch stopped before the end, or inside a Submission why a
// line has no delivery. A stopped watch can continue after its cursor once the
// cause is gone.
type Error struct {
	Code       string `json:"code"`
	ReasonCode string `json:"reason_code,omitempty"`
	Stage      string `json:"stage"`
	NextAction string `json:"next_action"`
	// WinnerMessageID names the reply that a question took instead.
	WinnerMessageID string `json:"winner_message_id,omitempty"`
	Message         string `json:"message"`
}

var ErrTooLarge = errors.New("attach record exceeds its size limit")

// Encode returns the record as one line.
func (r Record) Encode() ([]byte, error) {
	r.SchemaVersion = SchemaVersion
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if len(data)+1 > MaxBytes {
		return nil, ErrTooLarge
	}
	return append(data, '\n'), nil
}
