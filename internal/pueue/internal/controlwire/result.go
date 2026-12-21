package controlwire

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

type Result struct {
	Started      bool                        `json:"started"`
	PID          int                         `json:"pid"`
	ExitCode     int                         `json:"exit_code"`
	StdoutBase64 string                      `json:"stdout_base64,omitempty"`
	StderrBase64 string                      `json:"stderr_base64,omitempty"`
	Snapshot     *controlOwnerSnapshotRecord `json:"snapshot,omitempty"`
	ErrorMessage string                      `json:"error_message,omitempty"`
	ErrorKind    string                      `json:"error_kind,omitempty"`
	Errno        int                         `json:"errno,omitempty"`
	ControlLimit bool                        `json:"control_limit,omitempty"`
}

type controlOwnerSnapshotRecord struct {
	Jobs   []controlOwnerJobRecord            `json:"jobs"`
	Groups map[string]controlOwnerGroupRecord `json:"groups"`
}

type controlOwnerJobRecord struct {
	ID              int64          `json:"id"`
	Label           *string        `json:"label,omitempty"`
	State           protocol.State `json:"state"`
	Group           string         `json:"group"`
	Succeeded       bool           `json:"succeeded"`
	OriginalCommand string         `json:"original_command,omitempty"`
}

type controlOwnerGroupRecord struct {
	Status        string `json:"status"`
	ParallelTasks uint64 `json:"parallel_tasks"`
}

type controlExitError struct {
	code    int
	message string
}

func NewExitError(code int, message string) *controlExitError {
	return &controlExitError{code: code, message: message}
}

func (e *controlExitError) Error() string {
	if e == nil || e.message == "" {
		return "supervisor control process exited unsuccessfully"
	}
	return e.message
}

func (e *controlExitError) ExitCode() int {
	if e == nil {
		return -1
	}
	return e.code
}

func (e *controlExitError) Exited() bool { return e != nil }

func EncodeResult(result transport.CommandResult) *Result {
	record := &Result{
		Started:      result.Started,
		PID:          result.PID,
		ExitCode:     result.ExitCode,
		StdoutBase64: base64.StdEncoding.EncodeToString(result.Stdout),
		StderrBase64: base64.StdEncoding.EncodeToString(result.Stderr),
	}
	if snapshot, ok := result.Snapshot(); ok {
		copy := snapshotRecord(snapshot)
		record.Snapshot = &copy
	}
	if result.Err == nil {
		return record
	}
	record.ErrorMessage = result.Err.Error()
	record.ControlLimit = errors.Is(result.Err, protocol.ErrControlLimit)
	record.ErrorKind, record.Errno = commandCompletionRecordKind(result)
	return record
}

func DecodeResult(record *Result) (transport.CommandResult, error) {
	if err := validateControlOwnerResultRecord(record); err != nil {
		return transport.CommandResult{}, err
	}
	stdout, err := decodeControlOwnerOutput(record.StdoutBase64)
	if err != nil {
		return transport.CommandResult{}, err
	}
	stderr, err := decodeControlOwnerOutput(record.StderrBase64)
	if err != nil {
		return transport.CommandResult{}, err
	}
	result := transport.CommandResult{
		Started:  record.Started,
		PID:      record.PID,
		ExitCode: record.ExitCode,
		Stdout:   stdout,
		Stderr:   stderr,
	}
	if record.Snapshot != nil {
		snapshot, snapshotErr := snapshotFromRecord(*record.Snapshot)
		if snapshotErr != nil {
			return transport.CommandResult{}, snapshotErr
		}
		result.SetSnapshot(snapshot)
	}
	result.Err, err = controlOwnerErrorFromRecord(record)
	if err != nil {
		return transport.CommandResult{}, err
	}
	return result, nil
}

func validateControlOwnerResultRecord(record *Result) error {
	if record == nil || record.ExitCode < -1 {
		return protocol.ErrConfiguration
	}
	if record.Started {
		if record.PID <= 0 {
			return protocol.ErrConfiguration
		}
	} else if record.PID != 0 || record.ExitCode != -1 {
		return protocol.ErrConfiguration
	}
	return validateControlOwnerErrorFields(record)
}

func decodeControlOwnerOutput(encoded string) ([]byte, error) {
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(decoded) > protocol.MaxControlBytes {
		return nil, protocol.ErrConfiguration
	}
	return decoded, nil
}

func snapshotRecord(snapshot queuestatus.QueueSnapshot) controlOwnerSnapshotRecord {
	record := controlOwnerSnapshotRecord{
		Jobs:   make([]controlOwnerJobRecord, len(snapshot.Jobs)),
		Groups: make(map[string]controlOwnerGroupRecord, len(snapshot.Groups)),
	}
	for index, job := range snapshot.Jobs {
		record.Jobs[index] = controlOwnerJobRecord{
			ID: job.ID, Label: job.Label, State: job.State, Group: job.Group,
			Succeeded: job.Succeeded, OriginalCommand: queuestatus.OriginalCommand(job),
		}
	}
	for name, group := range snapshot.Groups {
		record.Groups[name] = controlOwnerGroupRecord(group)
	}
	return record
}

func snapshotFromRecord(record controlOwnerSnapshotRecord) (queuestatus.QueueSnapshot, error) {
	snapshot := queuestatus.QueueSnapshot{Jobs: make([]queuestatus.Job, len(record.Jobs)), Groups: make(map[string]queuestatus.Group, len(record.Groups))}
	for index, job := range record.Jobs {
		if job.ID < 0 || (job.State != protocol.StateUnknown && job.State != protocol.StateQueued && job.State != protocol.StateStashed && job.State != protocol.StateRunning && job.State != protocol.StateEnded) ||
			job.Group == "" || len(job.OriginalCommand) > protocol.MaxControlBytes || strings.IndexByte(job.OriginalCommand, 0) >= 0 {
			return queuestatus.QueueSnapshot{}, protocol.ErrConfiguration
		}
		if job.Label != nil {
			label := *job.Label
			job.Label = &label
		}
		snapshot.Jobs[index] = queuestatus.WithOriginalCommand(queuestatus.Job{
			ID: job.ID, Label: job.Label, State: job.State, Group: job.Group,
			Succeeded: job.Succeeded,
		}, job.OriginalCommand)
	}
	for name, group := range record.Groups {
		if name == "" || group.Status == "" {
			return queuestatus.QueueSnapshot{}, protocol.ErrConfiguration
		}
		snapshot.Groups[name] = queuestatus.Group(group)
	}
	return snapshot, nil
}
