// Package setting owns the person's choice of question alerts. One record per
// state root covers every provider. A root without one uses Default.
package setting

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/callback/limits"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// DefaultTimeout bounds a command whose limit the person did not choose.
const DefaultTimeout = 10 * time.Second

// ErrInvalid means the saved choice cannot be used as it is.
var ErrInvalid = errors.New("saved alert setting is invalid")

// ErrRefused means the change was not saved because it is not a valid choice.
var ErrRefused = errors.New("alert setting change was refused")

// Command is the person's own program, run beside the desktop alert.
type Command struct {
	Executable string        `json:"executable"`
	Timeout    time.Duration `json:"timeout_nanos"`
}

// Setting is the whole choice.
type Setting struct {
	Desktop bool     `json:"desktop"`
	Command *Command `json:"command,omitempty"`
}

func Default() Setting { return Setting{Desktop: true} }

func (s Setting) Validate() error {
	if s.Command == nil {
		return nil
	}
	return s.Command.Validate()
}

func (c Command) Validate() error {
	if !limits.CleanAbsolutePath(c.Executable) {
		return errors.New("alert command requires a clean absolute executable path")
	}
	if !limits.PlainPath(c.Executable) {
		return errors.New("alert command path contains control characters")
	}
	if !limits.ValidTimeout(c.Timeout) {
		return errors.New("alert command timeout must be positive and at most 1m")
	}
	return nil
}

// record names each field: the strict record reader refuses embedded ones.
type record struct {
	SchemaVersion int      `json:"schema_version"`
	RootID        string   `json:"root_id"`
	Desktop       bool     `json:"desktop"`
	Command       *Command `json:"command,omitempty"`
}

// Load reads the choice without creating anything.
func Load(ctx context.Context, store *taskdir.Store) (_ Setting, resultErr error) {
	directory, err := store.OpenAlertSettingContext(ctx, false)
	if task.RecordAbsent(err) {
		return Default(), nil
	}
	if err != nil {
		return Setting{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	run := func(read func(*taskdir.ControlTransaction) error) error {
		return directory.ReadWithLock(ctx, taskdir.ProveControlReads, read)
	}
	return taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (Setting, error) {
		return read(tx, store.RootID)
	})
}

// Change saves the choice that change makes from the current one.
func Change(ctx context.Context, store *taskdir.Store, change func(Setting) (Setting, error)) (_ Setting, resultErr error) {
	directory, err := store.OpenAlertSettingContext(ctx, true)
	if err != nil {
		return Setting{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	run := func(write func(*taskdir.ControlTransaction) error) error { return directory.WithLock(ctx, write) }
	return taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (Setting, error) {
		current, err := read(tx, store.RootID)
		if err != nil {
			return Setting{}, err
		}
		next, err := change(current)
		if err == nil {
			err = next.Validate()
		}
		if err != nil {
			return Setting{}, tx.Refuse(errors.Join(ErrRefused, err))
		}
		return next, tx.ReplaceAlertSetting(record{SchemaVersion: task.SchemaVersion, RootID: store.RootID, Desktop: next.Desktop, Command: next.Command})
	})
}

func read(tx *taskdir.ControlTransaction, rootID string) (Setting, error) {
	var saved record
	if err := tx.Read(taskdir.AlertSettingName, &saved); err != nil {
		if task.RecordAbsent(err) {
			return Default(), nil
		}
		return Setting{}, err
	}
	if saved.SchemaVersion != task.SchemaVersion || saved.RootID != rootID {
		return Setting{}, tx.Refuse(errors.Join(ErrInvalid, recordfault.ErrIdentityMismatch))
	}
	choice := Setting{Desktop: saved.Desktop, Command: saved.Command}
	if err := choice.Validate(); err != nil {
		return Setting{}, tx.Refuse(errors.Join(ErrInvalid, err))
	}
	return choice, nil
}
