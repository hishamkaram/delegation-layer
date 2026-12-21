package statuscache

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	headerKind = "task-observation-header"
	jobKind    = "task-observation-job"
	footerKind = "task-observation-footer"
)

var errInvalid = errors.New("invalid private task observation")

// recordHeader identifies one complete live queue snapshot.
// FlightID is a freshness token, not durable task state: only callers that
// entered before its publication may reuse the snapshot.
type recordHeader struct {
	SchemaVersion int                         `json:"schema_version"`
	Kind          string                      `json:"kind"`
	FlightID      string                      `json:"flight_id"`
	Binding       supervisorref.SupervisorRef `json:"binding"`
	JobCount      int                         `json:"job_count"`
}

type jobRecord struct {
	Kind      string         `json:"kind"`
	ID        int64          `json:"id"`
	Label     string         `json:"label"`
	State     protocol.State `json:"state"`
	Group     string         `json:"group"`
	Succeeded bool           `json:"succeeded"`
}

type recordFooter struct {
	Kind     string `json:"kind"`
	JobCount int    `json:"job_count"`
}

// Flight identifies a generation-bound queue snapshot. A missing or invalid
// record has the zero value and never satisfies a request for reuse.
type Flight string

func (f Flight) Reusable(entry Flight) bool {
	return f != "" && f != entry
}

// EntryFlight reads just the header before acquiring the observation lock.
func EntryFlight(file io.Reader, binding supervisorref.SupervisorRef) Flight {
	reader := bufio.NewReaderSize(file, protocol.MaxControlBytes+1)
	line, prefix, err := reader.ReadLine()
	if err != nil || prefix || !utf8.Valid(line) {
		return ""
	}
	var header recordHeader
	if err = controlrecord.DecodeStrict(line, &header); err != nil || validateHeader(header, binding) != nil {
		return ""
	}
	return Flight(header.FlightID)
}

// Decode reads a complete, newline-terminated snapshot under the caller's lock.
// A malformed snapshot is a cache miss, never a queue observation.
func Decode(file io.Reader, binding supervisorref.SupervisorRef) (queuestatus.QueueSnapshot, Flight) {
	reader := bufio.NewReaderSize(file, protocol.MaxControlBytes+1)
	header, valid := readHeader(reader, binding)
	if !valid {
		return queuestatus.QueueSnapshot{}, ""
	}
	jobs, valid := readJobs(reader, header.JobCount)
	if !valid || !readFooter(reader, header.JobCount) {
		return queuestatus.QueueSnapshot{}, ""
	}
	return queuestatus.QueueSnapshot{Jobs: jobs}, Flight(header.FlightID)
}

func readHeader(reader *bufio.Reader, binding supervisorref.SupervisorRef) (recordHeader, bool) {
	line, err := readLine(reader)
	if err != nil {
		return recordHeader{}, false
	}
	var header recordHeader
	if err := controlrecord.DecodeStrict(line, &header); err != nil {
		return recordHeader{}, false
	}
	if err := validateHeader(header, binding); err != nil {
		return recordHeader{}, false
	}
	return header, true
}

func readJobs(reader *bufio.Reader, count int) ([]queuestatus.Job, bool) {
	jobs := make([]queuestatus.Job, 0)
	seenIDs := make(map[int64]struct{})
	for range count {
		line, err := readLine(reader)
		if err != nil {
			return nil, false
		}
		var row jobRecord
		if err := controlrecord.DecodeStrict(line, &row); err != nil {
			return nil, false
		}
		if err := validateJob(row); err != nil {
			return nil, false
		}
		if _, duplicate := seenIDs[row.ID]; duplicate {
			return nil, false
		}
		seenIDs[row.ID] = struct{}{}
		label := row.Label
		jobs = append(jobs, queuestatus.Job{ID: row.ID, Label: &label, State: row.State, Group: row.Group, Succeeded: row.Succeeded})
	}
	return jobs, true
}

func readFooter(reader *bufio.Reader, jobCount int) bool {
	line, err := readLine(reader)
	if err != nil {
		return false
	}
	var footer recordFooter
	if decodeErr := controlrecord.DecodeStrict(line, &footer); decodeErr != nil || footer.Kind != footerKind || footer.JobCount != jobCount {
		return false
	}
	line, err = readLine(reader)
	return errors.Is(err, io.EOF) && len(line) == 0
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	line, prefix, err := reader.ReadLine()
	if prefix || len(line) > protocol.MaxControlBytes || !utf8.Valid(line) {
		return nil, errInvalid
	}
	return line, err
}

func validateHeader(header recordHeader, binding supervisorref.SupervisorRef) error {
	if header.SchemaVersion != task.SchemaVersion || header.Kind != headerKind || header.JobCount < 0 {
		return errInvalid
	}
	if err := recordid.ValidateTaskID(header.FlightID); err != nil {
		return errInvalid
	}
	if err := generationref.Validate(header.Binding); err != nil || !generationref.Matches(header.Binding, binding) {
		return errInvalid
	}
	return nil
}

func validateJob(row jobRecord) error {
	if row.Kind != jobKind || row.ID < 0 || row.Label == "" {
		return errInvalid
	}
	switch row.State {
	case protocol.StateUnknown, protocol.StateQueued, protocol.StateStashed, protocol.StateRunning, protocol.StateEnded:
		return nil
	default:
		return errInvalid
	}
}

func Encode(binding supervisorref.SupervisorRef, snapshot queuestatus.QueueSnapshot) ([]byte, error) {
	flightID, err := randomid.NewTaskID()
	if err != nil {
		return nil, err
	}
	jobs := make([]queuestatus.Job, 0, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		if job.Label != nil {
			jobs = append(jobs, job)
		}
	}
	header := recordHeader{
		SchemaVersion: task.SchemaVersion,
		Kind:          headerKind,
		FlightID:      flightID,
		Binding:       binding,
		JobCount:      len(jobs),
	}
	var data bytes.Buffer
	if err = appendRecord(&data, header); err != nil {
		return nil, err
	}
	for _, job := range jobs {
		row := jobRecord{
			Kind:      jobKind,
			ID:        job.ID,
			Label:     *job.Label,
			State:     job.State,
			Group:     job.Group,
			Succeeded: job.Succeeded,
		}
		if err = appendRecord(&data, row); err != nil {
			return nil, err
		}
	}
	if err = appendRecord(&data, recordFooter{Kind: footerKind, JobCount: len(jobs)}); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func appendRecord[T any](destination *bytes.Buffer, record T) error {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return err
	}
	if len(data) > protocol.MaxControlBytes {
		return fmt.Errorf("%w: private task observation record", protocol.ErrControlLimit)
	}
	_, err = destination.Write(data)
	return err
}
