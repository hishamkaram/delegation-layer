package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	privateRuntimeSessionRecordName = "daemon.session.json"
	privateRuntimeSessionVersion    = 1
)

// privateRuntimeSessionRecord is the security session in which the owner that
// started the current private daemon was running. pueued inherits that session
// at exec, and so do the provider tasks it launches.
//
// Owner: the canonical daemon starter (startDaemonWithAuthorization) is its only
// writer; every Start atomically replaces it. Readers trust it only while the
// recorded PID and native start token still identify the live daemon, so a
// record left by an earlier daemon reads as unrecorded, never as current.
// An owner that adopts a daemon it did not start never writes it.
type privateRuntimeSessionRecord struct {
	Version    int                    `json:"version"`
	BootID     string                 `json:"boot_id"`
	PID        int                    `json:"pid"`
	StartToken string                 `json:"start_token"`
	Session    macsession.Observation `json:"session"`
}

func (r privateRuntimeSessionRecord) validate() error {
	if r.Version != privateRuntimeSessionVersion || r.BootID == "" || r.PID <= 0 || r.StartToken == "" || !r.Session.Valid() {
		return fmt.Errorf("%w: invalid private runtime session record", ErrBinding)
	}
	return nil
}

func privateRuntimeSessionPath(stateRoot string) string {
	return filepath.Join(stateRoot, privateSupervisorDirectory, privateRuntimeSessionRecordName)
}

// sampleStarterSession observes the session the daemon will inherit. It is
// sampled in the starting process just before Start: a process keeps its
// security session across fork and exec.
func sampleStarterSession() (macsession.Observation, bool) {
	if !macsession.Supported() {
		return macsession.Observation{}, false
	}
	return macsession.Current(), true
}

// recordPrivateRuntimeSession publishes the session for the exact daemon just
// born. It is advisory: its failure is reported and never changes the Start,
// the sole Wait, or the start result.
func recordPrivateRuntimeSession(stateRoot string, pid int, session macsession.Observation) error {
	base := filepath.Join(stateRoot, privateSupervisorDirectory)
	info, err := os.Lstat(base)
	if errors.Is(err, os.ErrNotExist) {
		// A daemon outside a private state root has no supervisor directory to describe.
		return nil
	}
	if err != nil || !info.IsDir() {
		return errors.Join(fmt.Errorf("%w: private supervisor directory unavailable for runtime session record", ErrBinding), err)
	}
	// The record uses the execution target's native process observer, not the
	// birth reference, so its start token has the representation its reader
	// compares against.
	process, err := observeNativePrivateProcess(pid)
	if err != nil {
		return fmt.Errorf("%w: observe started private daemon for runtime session record: %w", ErrBinding, err)
	}
	if !process.Present || process.StartToken == "" {
		return fmt.Errorf("%w: started private daemon exited before its runtime session was recorded", ErrBinding)
	}
	bootID, err := lifetime.BootID()
	if err != nil {
		return fmt.Errorf("%w: read boot identity for runtime session record: %w", ErrBinding, err)
	}
	record := privateRuntimeSessionRecord{Version: privateRuntimeSessionVersion, BootID: bootID, PID: pid, StartToken: process.StartToken, Session: session}
	if err = record.validate(); err != nil {
		return err
	}
	data, err := task.MarshalCanonical(record)
	if err != nil {
		return fmt.Errorf("%w: encode private runtime session record: %w", ErrBinding, err)
	}
	return replacePrivateRecordAtomic(base, privateRuntimeSessionPath(stateRoot), privateRecordStagePrefix, "private runtime session", data, false)
}

// RuntimeSessionState is the read-only fact about which session runs the
// current private daemon. The zero value is no fact.
type RuntimeSessionState uint8

const (
	// RuntimeSessionUnknown means the daemon or its record could not be verified.
	RuntimeSessionUnknown RuntimeSessionState = iota
	// RuntimeSessionAbsent means no private daemon is running for the root.
	RuntimeSessionAbsent
	// RuntimeSessionUnrecorded means a verified daemon runs but no record
	// describes it, as for a daemon started by an earlier release or adopted.
	RuntimeSessionUnrecorded
	// RuntimeSessionRecorded means the record describes the verified live daemon.
	RuntimeSessionRecorded
)

// RuntimeSession is one passive observation. Session is meaningful only when
// State is RuntimeSessionRecorded.
type RuntimeSession struct {
	State   RuntimeSessionState
	Session macsession.Observation
}

// ObservePrivateRuntimeSession reports the session of the live private daemon
// without locks, writes, start or repair. An error accompanies an unknown state.
func ObservePrivateRuntimeSession(ctx context.Context, stateRoot string, options Options) (RuntimeSession, error) {
	target, err := ObservePrivateExecutionTarget(ctx, stateRoot, options)
	if err != nil {
		return RuntimeSession{}, err
	}
	switch target.State() {
	case ExecutionTargetAbsent:
		return RuntimeSession{State: RuntimeSessionAbsent}, nil
	case ExecutionTargetRunning:
		return matchPrivateRuntimeSession(stateRoot, target)
	case ExecutionTargetUnknown:
		return RuntimeSession{}, fmt.Errorf("%w: private daemon state is unknown", ErrExecutionTargetUnverified)
	}
	return RuntimeSession{}, fmt.Errorf("%w: unsupported private daemon state", ErrExecutionTargetUnverified)
}

func matchPrivateRuntimeSession(stateRoot string, target ExecutionTarget) (RuntimeSession, error) {
	data, err := readRegular(privateRuntimeSessionPath(stateRoot), MaxControlBytes)
	if errors.Is(err, os.ErrNotExist) {
		return RuntimeSession{State: RuntimeSessionUnrecorded}, nil
	}
	if err != nil {
		return RuntimeSession{}, fmt.Errorf("%w: read private runtime session record: %w", ErrBinding, err)
	}
	var record privateRuntimeSessionRecord
	if err = task.DecodeStrict(data, &record); err != nil {
		return RuntimeSession{}, fmt.Errorf("%w: decode private runtime session record: %w", ErrBinding, err)
	}
	if err = record.validate(); err != nil {
		return RuntimeSession{}, err
	}
	bootID, err := lifetime.BootID()
	if err != nil {
		return RuntimeSession{}, fmt.Errorf("%w: read boot identity: %w", ErrBinding, err)
	}
	if lifetime.CompareBootIDs(record.BootID, bootID) != lifetime.BootSame || record.PID != target.PID() || record.StartToken != target.StartToken() {
		return RuntimeSession{State: RuntimeSessionUnrecorded}, nil
	}
	return RuntimeSession{State: RuntimeSessionRecorded, Session: record.Session}, nil
}
