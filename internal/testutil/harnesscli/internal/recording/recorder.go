package recording

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookaction"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/persistence"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
)

var errRecorderDuplicate = errors.New("supervisor event recorder received a duplicate event")

type processReceipt struct {
	SchemaVersion int      `json:"schema_version"`
	InvocationID  string   `json:"invocation_id"`
	PID           int      `json:"pid"`
	Argv          []string `json:"argv"`
	Entry         string   `json:"entry"`
	Completed     string   `json:"completed,omitempty"`
	ExitCode      int      `json:"exit_code"`
	Failed        bool     `json:"failed"`
	Error         string   `json:"error,omitempty"`
}

type eventEnvelope struct {
	SchemaVersion int                         `json:"schema_version"`
	Kind          string                      `json:"kind"`
	InvocationID  string                      `json:"invocation_id"`
	Sequence      uint64                      `json:"sequence"`
	Name          string                      `json:"name,omitempty"`
	PID           int                         `json:"pid"`
	Argv          []string                    `json:"argv"`
	At            string                      `json:"at"`
	Command       *queueprotocol.CommandEvent `json:"command,omitempty"`
}

type supervisorCompletion struct {
	SchemaVersion int                        `json:"schema_version"`
	Kind          string                     `json:"kind"`
	InvocationID  string                     `json:"invocation_id"`
	CommandID     string                     `json:"command_id"`
	PID           int                        `json:"pid"`
	ExitCode      int                        `json:"exit_code"`
	Argv          []string                   `json:"argv"`
	Completed     string                     `json:"completed"`
	Failed        bool                       `json:"failed"`
	Command       queueprotocol.CommandEvent `json:"command"`
}

type wrapperState struct {
	receipt   processReceipt
	sequence  uint64
	completed bool
}

type supervisorState struct {
	dir       string
	sequence  uint64
	completed bool
}

type Recorder struct {
	mu       sync.Mutex
	root     string
	mode     hookconfig.HookMode
	wrapper  *wrapperState
	commands map[string]*supervisorState
	err      error
}

func New(cfg settings.HarnessConfig) *Recorder {
	return &Recorder{
		root:     cfg.EventsDirectory,
		mode:     cfg.Hooks.Mode,
		commands: make(map[string]*supervisorState),
	}
}

func (r *Recorder) Begin(argv []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wrapper != nil {
		return errRecorderDuplicate
	}
	if err := os.MkdirAll(r.root, 0o700); err != nil {
		r.recordErrorLocked(err)
		return err
	}
	id, err := randomid.NewRandomID()
	if err != nil {
		r.recordErrorLocked(err)
		return err
	}
	dir := filepath.Join(r.root, id)
	if err = os.Mkdir(dir, 0o700); err != nil {
		r.recordErrorLocked(err)
		return err
	}
	receipt := processReceipt{
		SchemaVersion: 1,
		InvocationID:  id,
		PID:           os.Getpid(),
		Argv:          append([]string(nil), argv...),
		Entry:         time.Now().UTC().Format(time.RFC3339Nano),
		ExitCode:      -1,
	}
	if err = persistence.WriteExclusive(filepath.Join(dir, "entry.json"), receipt); err != nil {
		r.recordErrorLocked(err)
		return err
	}
	r.wrapper = &wrapperState{receipt: receipt}
	return nil
}

func (r *Recorder) ExecutionHooks(cfg hookconfig.HookConfig) execution.Hooks {
	return hookaction.Bind(cfg, r.executionEvent, r.recordError, hookaction.Wait)
}

func (r *Recorder) executionEvent(name string) {
	abandon := false
	r.mu.Lock()
	if r.wrapper == nil {
		r.mu.Unlock()
		return
	}
	if r.wrapper.completed {
		r.recordErrorLocked(errRecorderDuplicate)
		r.mu.Unlock()
		return
	}
	r.wrapper.sequence++
	event := eventEnvelope{
		SchemaVersion: 1,
		Kind:          "execution",
		InvocationID:  r.wrapper.receipt.InvocationID,
		Sequence:      r.wrapper.sequence,
		Name:          name,
		PID:           r.wrapper.receipt.PID,
		Argv:          append([]string(nil), r.wrapper.receipt.Argv...),
		At:            time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := persistence.WriteExclusive(filepath.Join(r.root, r.wrapper.receipt.InvocationID, fmt.Sprintf("event-%06d.json", r.wrapper.sequence)), event); err != nil {
		r.recordErrorLocked(err)
	}
	if r.mode == hookconfig.HookAbandonBeforeSeal && name == "completion-observed" {
		if err := r.writeWrapperCompletionLocked(73, "abandon-before-seal"); err != nil {
			r.recordErrorLocked(err)
		}
		abandon = true
	}
	r.mu.Unlock()
	if abandon {
		os.Exit(73)
	}
}

func (r *Recorder) SupervisorEvent(command queueprotocol.CommandEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wrapper == nil {
		return
	}
	if err := recordid.ValidateTaskID(command.CommandID); err != nil {
		r.recordErrorLocked(err)
		return
	}
	switch command.Stage {
	case "entry":
		r.recordSupervisorEntryLocked(command)
	case "started", "completed":
		r.recordSupervisorProgressLocked(command)
	default:
		r.recordErrorLocked(fmt.Errorf("unknown supervisor event stage %q", command.Stage))
	}
}

func (r *Recorder) recordSupervisorEntryLocked(command queueprotocol.CommandEvent) {
	if _, exists := r.commands[command.CommandID]; exists {
		r.recordErrorLocked(errRecorderDuplicate)
		return
	}
	dir := filepath.Join(r.root, command.CommandID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		r.recordErrorLocked(err)
		return
	}
	event := eventEnvelope{
		SchemaVersion: 1,
		Kind:          "supervisor",
		InvocationID:  command.CommandID,
		Sequence:      0,
		PID:           command.PID,
		Argv:          append([]string(nil), command.Argv...),
		At:            time.Now().UTC().Format(time.RFC3339Nano),
		Command:       commandPointer(command),
	}
	if err := persistence.WriteExclusive(filepath.Join(dir, "entry.json"), event); err != nil {
		r.recordErrorLocked(err)
		return
	}
	r.commands[command.CommandID] = &supervisorState{dir: dir}
}

func (r *Recorder) recordSupervisorProgressLocked(command queueprotocol.CommandEvent) {
	state, exists := r.commands[command.CommandID]
	if !exists {
		r.recordErrorLocked(fmt.Errorf("supervisor event %s had no entry", command.CommandID))
		return
	}
	if state.completed {
		r.recordErrorLocked(errRecorderDuplicate)
		return
	}
	if command.Stage == "completed" {
		completion := supervisorCompletion{
			SchemaVersion: 1,
			Kind:          "supervisor",
			InvocationID:  command.CommandID,
			CommandID:     command.CommandID,
			PID:           command.PID,
			ExitCode:      command.ExitCode,
			Argv:          append([]string(nil), command.Argv...),
			Completed:     time.Now().UTC().Format(time.RFC3339Nano),
			Failed:        command.PID <= 0 || command.ExitCode != 0,
			Command:       command,
		}
		if err := persistence.WriteExclusive(filepath.Join(state.dir, "completion.json"), completion); err != nil {
			r.recordErrorLocked(err)
			return
		}
		state.completed = true
		return
	}
	state.sequence++
	event := eventEnvelope{
		SchemaVersion: 1,
		Kind:          "supervisor",
		InvocationID:  command.CommandID,
		Sequence:      state.sequence,
		PID:           command.PID,
		Argv:          append([]string(nil), command.Argv...),
		At:            time.Now().UTC().Format(time.RFC3339Nano),
		Command:       commandPointer(command),
	}
	if err := persistence.WriteExclusive(filepath.Join(state.dir, fmt.Sprintf("event-%06d.json", state.sequence)), event); err != nil {
		r.recordErrorLocked(err)
	}
}

func (r *Recorder) Finish(code int, errorText string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wrapper == nil {
		return r.err
	}
	if r.wrapper.completed {
		return errors.Join(r.err, errRecorderDuplicate)
	}
	if r.err != nil && errorText == "" {
		errorText = r.err.Error()
	}
	if err := r.writeWrapperCompletionLocked(code, errorText); err != nil {
		r.recordErrorLocked(err)
	}
	return r.err
}

func (r *Recorder) writeWrapperCompletionLocked(code int, errorText string) error {
	if r.wrapper.completed {
		return errRecorderDuplicate
	}
	receipt := r.wrapper.receipt
	receipt.Completed = time.Now().UTC().Format(time.RFC3339Nano)
	receipt.ExitCode = code
	receipt.Failed = code != 0 || r.err != nil
	receipt.Error = errorText
	if err := persistence.WriteExclusive(filepath.Join(r.root, receipt.InvocationID, "completion.json"), receipt); err != nil {
		return err
	}
	r.wrapper.receipt = receipt
	r.wrapper.completed = true
	return nil
}

func (r *Recorder) recordErrorLocked(err error) {
	if err != nil {
		r.err = errors.Join(r.err, err)
	}
}

func (r *Recorder) recordError(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	r.recordErrorLocked(err)
	r.mu.Unlock()
}

func commandPointer(command queueprotocol.CommandEvent) *queueprotocol.CommandEvent {
	copy := command
	copy.Argv = append([]string(nil), command.Argv...)
	return &copy
}
