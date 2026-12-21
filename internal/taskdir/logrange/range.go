package logrange

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const MaxBytes int64 = 64 << 10

var (
	ErrObjectReplaced = errors.New("log object replaced")
	ErrTruncated      = errors.New("log truncated")
	ErrCursor         = errors.New("invalid log cursor")
)

// Range is a bounded observation. WholeSHA256 is expected sealed metadata;
// RangeSHA256 describes only Data. A live range grants no publication authority.
type Range struct {
	Stream       string `json:"stream"`
	Offset       int64  `json:"offset"`
	Length       int64  `json:"length"`
	ObservedSize int64  `json:"observed_size"`
	Sealed       bool   `json:"sealed"`
	WholeSHA256  string `json:"whole_sha256,omitempty"`
	RangeSHA256  string `json:"range_sha256,omitempty"`
	Cursor       string `json:"cursor"`
	Data         []byte `json:"-"`
}

type logCursor struct {
	Version int    `json:"version"`
	RootID  string `json:"root_id"`
	TaskID  string `json:"task_id"`
	Stream  string `json:"stream"`
	Object  string `json:"object"`
	Offset  int64  `json:"offset"`
	Size    int64  `json:"size"`
}

func parseLogCursor(value string) (logCursor, error) {
	var cursor logCursor
	if len(value) > 2048 {
		return cursor, ErrCursor
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, ErrCursor
	}
	if err = controlrecord.DecodeStrict(data, &cursor); err != nil {
		return cursor, ErrCursor
	}
	if cursor.Version != 1 || cursor.Offset < 0 || cursor.Size < cursor.Offset || (cursor.Stream != "stdout" && cursor.Stream != "stderr") {
		return cursor, ErrCursor
	}
	if recordid.ValidateRootID(cursor.RootID) != nil || recordid.ValidateTaskID(cursor.TaskID) != nil || taskdigest.ValidateSHA256(cursor.Object) != nil {
		return cursor, ErrCursor
	}
	return cursor, nil
}

// Offset decodes an observation offset only. ReadTaskLogRange checks
// its task, stream and native object before using it for a read.
func Offset(value string) (int64, error) {
	cursor, err := parseLogCursor(value)
	return cursor.Offset, err
}

func Validate(value, rootID, id, stream string, offset int64) error {
	cursor, err := parseLogCursor(value)
	if err != nil {
		return err
	}
	if cursor.RootID != rootID || cursor.TaskID != id || cursor.Stream != stream || cursor.Offset != offset {
		return ErrCursor
	}
	return nil
}

func ValidateInput(id, stream string, offset, limit int64) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	if (stream != "stdout" && stream != "stderr") || offset < 0 || limit < 1 || limit > MaxBytes {
		return ErrCursor
	}
	return nil
}

func Observe(rootID, id, stream, object string, offset, size int64, sealed bool, wholeDigest string, data []byte) (Range, error) {
	cursor := logCursor{Version: 1, RootID: rootID, TaskID: id, Stream: stream, Object: object, Offset: offset, Size: size}
	result := Range{Stream: cursor.Stream, Offset: cursor.Offset, Length: int64(len(data)), ObservedSize: cursor.Size, Sealed: sealed, WholeSHA256: wholeDigest, Data: data}
	if len(data) > 0 {
		result.RangeSHA256 = taskdigest.ComputeSHA256(data)
	}
	cursor.Offset += int64(len(data))
	cursorData, err := json.Marshal(cursor)
	if err != nil {
		return result, err
	}
	result.Cursor = base64.RawURLEncoding.EncodeToString(cursorData)
	return result, nil
}

func (c logCursor) CheckObject(object string, size, offset int64) error {
	if c.Object != "" && c.Object != object {
		return ErrObjectReplaced
	}
	if (c.Object != "" && size < c.Size) || offset > size {
		return ErrTruncated
	}
	return nil
}

func Bind(expected, rootID, id, stream string, offset int64) (logCursor, error) {
	if expected == "" {
		return logCursor{}, nil
	}
	if err := Validate(expected, rootID, id, stream, offset); err != nil {
		return logCursor{}, err
	}
	return parseLogCursor(expected)
}
