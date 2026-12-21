// Package status decodes Pueue queue observations and their scheduling facts.
package status

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

type Job struct {
	ID              int64
	Label           *string
	State           protocol.State
	Group           string
	Succeeded       bool
	originalCommand string
}

// Group records the bounded scheduling facts needed to verify an inspection
// queue. Neither a running group nor an ended job proves provider completion.
type Group struct {
	Status        string
	ParallelTasks uint64
}

// QueueSnapshot retains scheduling and successful worker-exit evidence without
// exposing queued command strings, process environments, or native error text.
type QueueSnapshot struct {
	Jobs   []Job
	Groups map[string]Group
}

// ParseStatus validates the observed serialized State/Task schema without
// pinning the supervisor release string. It does not return commands or task
// environment values in observations.
func ParseStatus(data []byte, version string) ([]Job, error) {
	snapshot, err := ParseQueueSnapshot(data, version)
	return snapshot.Jobs, err
}

// ParseQueueSnapshot validates the same bounded status schema as ParseStatus,
// retaining the group and worker-success facts used by native inspection.
func ParseQueueSnapshot(data []byte, version string) (QueueSnapshot, error) {
	return ParseQueueSnapshotStream(bytes.NewReader(data), version)
}

func CloneQueueSnapshot(snapshot QueueSnapshot) QueueSnapshot {
	result := QueueSnapshot{Jobs: slices.Clone(snapshot.Jobs), Groups: maps.Clone(snapshot.Groups)}
	for i := range result.Jobs {
		if result.Jobs[i].Label != nil {
			label := *result.Jobs[i].Label
			result.Jobs[i].Label = &label
		}
	}
	return result
}

func ParseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 0 || strconv.FormatInt(id, 10) != s {
		return 0, fmt.Errorf("%w: invalid numeric task ID", protocol.ErrUnknown)
	}
	return id, nil
}

func rawObject(raw []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%w: object required", protocol.ErrUnknown)
	}
	return obj, nil
}

func statusObject(raw []byte, names ...string) (map[string]json.RawMessage, error) {
	obj, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, present := obj[name]; !present {
			return nil, fmt.Errorf("%w: missing status field", protocol.ErrUnknown)
		}
	}
	return obj, nil
}

func decodeScalar[T any](raw []byte) (T, error) {
	var v T
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return v, protocol.ErrUnknown
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("%w: invalid scalar", protocol.ErrUnknown)
	}
	return v, nil
}

func parseJob(raw []byte, id int64) (Job, error) {
	obj, err := statusObject(raw, "id", "created_at", "original_command", "command", "path", "envs", "group", "dependencies", "priority", "label", "status")
	if err != nil {
		return Job{}, err
	}
	actualID, err := decodeScalar[int64](obj["id"])
	if err != nil || id != actualID {
		return Job{}, fmt.Errorf("%w: numeric row identity mismatch", protocol.ErrUnknown)
	}
	if fieldsErr := validateJobFields(obj); fieldsErr != nil {
		return Job{}, fieldsErr
	}
	var label *string
	if !bytes.Equal(bytes.TrimSpace(obj["label"]), []byte("null")) {
		s, labelErr := decodeScalar[string](obj["label"])
		if labelErr != nil {
			return Job{}, labelErr
		}
		label = &s
	}
	state, err := parseJobState(obj["status"], 0)
	if err != nil {
		return Job{}, err
	}
	group, err := decodeScalar[string](obj["group"])
	if err != nil {
		return Job{}, err
	}
	originalCommand, err := decodeScalar[string](obj["original_command"])
	if err != nil {
		return Job{}, err
	}
	succeeded, err := jobSucceeded(obj["status"], state)
	if err != nil {
		return Job{}, err
	}
	return Job{ID: id, Label: label, State: state, Group: group, Succeeded: succeeded, originalCommand: originalCommand}, nil
}

func jobSucceeded(raw []byte, state protocol.State) (bool, error) {
	if state != protocol.StateEnded {
		return false, nil
	}
	outer, err := rawObject(raw)
	if err != nil {
		return false, err
	}
	done, err := rawObject(outer["Done"])
	if err != nil {
		return false, err
	}
	// The state parser has already validated every result variant. Object
	// variants represent failure; only the decoded Success string qualifies.
	var result string
	return json.Unmarshal(done["result"], &result) == nil && result == "Success", nil
}

func validateJobFields(obj map[string]json.RawMessage) error {
	for _, key := range []string{"original_command", "command", "path"} {
		if _, err := decodeScalar[string](obj[key]); err != nil {
			return err
		}
	}
	if err := validateTime(obj["created_at"]); err != nil {
		return err
	}
	if _, err := decodeScalar[int32](obj["priority"]); err != nil {
		return err
	}
	if err := validateStringMap(obj["envs"]); err != nil {
		return err
	}
	dependencies, err := decodeScalar[[]int64](obj["dependencies"])
	if err != nil {
		return err
	}
	for _, id := range dependencies {
		if id < 0 {
			return protocol.ErrUnknown
		}
	}
	return nil
}

func validateStringMap(raw []byte) error {
	obj, err := rawObject(raw)
	if err != nil {
		return err
	}
	for _, value := range obj {
		if _, err := decodeScalar[string](value); err != nil {
			return err
		}
	}
	return nil
}

func ParseGroups(raw []byte) (map[string]Group, error) {
	groups, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	parsed := make(map[string]Group, len(groups))
	for name, raw := range groups {
		obj, err := statusObject(raw, "status", "parallel_tasks")
		if err != nil {
			return nil, err
		}
		s, err := decodeScalar[string](obj["status"])
		if err != nil || (s != "Running" && s != "Paused" && s != "Reset") {
			return nil, protocol.ErrUnknown
		}
		parallel, err := decodeScalar[uint64](obj["parallel_tasks"])
		if err != nil {
			return nil, err
		}
		parsed[name] = Group{Status: s, ParallelTasks: parallel}
	}
	return parsed, nil
}

func validateTime(raw []byte) error {
	s, err := decodeScalar[string](raw)
	if err != nil {
		return err
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
		return fmt.Errorf("%w: invalid timestamp", protocol.ErrUnknown)
	}
	return nil
}

func parseJobState(raw []byte, depth int) (protocol.State, error) {
	if depth > 32 {
		return protocol.StateUnknown, protocol.ErrUnknown
	}
	obj, err := rawObject(raw)
	if err != nil {
		return protocol.StateUnknown, protocol.ErrUnknown
	}
	var state protocol.State
	recognized := 0
	for variant, value := range obj {
		if !isStateVariant(variant) {
			// The outer object is an externally tagged lifecycle enum. Additive
			// fields inside a recognized variant remain forward-compatible, but
			// an unknown outer key may be a new lifecycle state. Treating it as
			// metadata could turn ambiguous supervisor evidence into success.
			return protocol.StateUnknown, protocol.ErrUnknown
		}
		recognized++
		if recognized > 1 {
			return protocol.StateUnknown, protocol.ErrUnknown
		}
		state, err = parseStateVariant(variant, value, depth)
		if err != nil {
			return protocol.StateUnknown, err
		}
	}
	if recognized != 1 {
		return protocol.StateUnknown, protocol.ErrUnknown
	}
	return state, nil
}

func isStateVariant(variant string) bool {
	switch variant {
	case "Queued", "Running", "Paused", "Stashed", "Done", "Locked":
		return true
	default:
		return false
	}
}

func parseStateVariant(variant string, raw []byte, depth int) (protocol.State, error) {
	switch variant {
	case "Queued":
		return timestampState(raw, protocol.StateQueued, "enqueued_at")
	case "Running", "Paused":
		return timestampState(raw, protocol.StateRunning, "enqueued_at", "start")
	case "Stashed":
		return stashedState(raw)
	case "Done":
		return doneState(raw)
	case "Locked":
		obj, err := statusObject(raw, "previous_status")
		if err != nil {
			return protocol.StateUnknown, err
		}
		if _, err := parseJobState(obj["previous_status"], depth+1); err != nil {
			return protocol.StateUnknown, err
		}
		return protocol.StateUnknown, nil
	default:
		return protocol.StateUnknown, fmt.Errorf("%w: unsupported task state", protocol.ErrUnknown)
	}
}

func timestampState(raw []byte, state protocol.State, fields ...string) (protocol.State, error) {
	obj, err := statusObject(raw, fields...)
	if err != nil {
		return protocol.StateUnknown, err
	}
	for _, field := range fields {
		if err := validateTime(obj[field]); err != nil {
			return protocol.StateUnknown, err
		}
	}
	return state, nil
}

func stashedState(raw []byte) (protocol.State, error) {
	obj, err := statusObject(raw, "enqueue_at")
	if err != nil {
		return protocol.StateUnknown, err
	}
	if bytes.Equal(bytes.TrimSpace(obj["enqueue_at"]), []byte("null")) {
		return protocol.StateStashed, nil
	}
	timestampErr := validateTime(obj["enqueue_at"])
	if timestampErr != nil {
		return protocol.StateUnknown, timestampErr
	}
	return protocol.StateUnknown, nil
}

func doneState(raw []byte) (protocol.State, error) {
	obj, err := statusObject(raw, "enqueued_at", "start", "end", "result")
	if err != nil {
		return protocol.StateUnknown, err
	}
	for _, key := range []string{"enqueued_at", "start", "end"} {
		if err := validateTime(obj[key]); err != nil {
			return protocol.StateUnknown, err
		}
	}
	if err := validateTaskResult(obj["result"]); err != nil {
		return protocol.StateUnknown, err
	}
	return protocol.StateEnded, nil
}

func validateTaskResult(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		case "Success", "Killed", "Errored", "DependencyFailed":
			return nil
		default:
			return protocol.ErrUnknown
		}
	}
	obj, err := rawObject(raw)
	if err != nil || len(obj) != 1 {
		return protocol.ErrUnknown
	}
	for key, value := range obj {
		switch key {
		case "Failed":
			_, err := decodeScalar[int32](value)
			return err
		case "FailedToSpawn":
			_, err := decodeScalar[string](value)
			return err
		default:
			return protocol.ErrUnknown
		}
	}
	return protocol.ErrUnknown
}

// OriginalCommand returns the parsed task command to internal control policy.
func OriginalCommand(job Job) string { return job.originalCommand }

func WithOriginalCommand(job Job, command string) Job {
	job.originalCommand = command
	return job
}
