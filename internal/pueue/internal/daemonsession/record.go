package daemonsession

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	privateRuntimeSessionRecordName = "daemon.session.json"
	privateRuntimeSessionVersion    = 1
)

// Record is the security session in which the owner that
// started the current private daemon was running. pueued inherits that session
// at exec, and so do the provider tasks it launches.
//
// Owner: the canonical daemon starter (startDaemonWithAuthorization) is its only
// writer; every Start atomically replaces it. Readers trust it only while the
// recorded PID and native start token still identify the live daemon, so a
// record left by an earlier daemon reads as unrecorded, never as current.
// An owner that adopts a daemon it did not start never writes it.
type Record struct {
	Version    int                    `json:"version"`
	BootID     string                 `json:"boot_id"`
	PID        int                    `json:"pid"`
	StartToken string                 `json:"start_token"`
	Session    macsession.Observation `json:"session"`
}

func (r Record) validate() error {
	if r.Version != privateRuntimeSessionVersion || r.BootID == "" || r.PID <= 0 || r.StartToken == "" || !r.Session.Valid() {
		return fmt.Errorf("%w: invalid private runtime session record", protocol.ErrBinding)
	}
	return nil
}

func Path(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, privateRuntimeSessionRecordName)
}

// Sample observes the session the daemon will inherit. It is
// sampled in the starting process just before Start: a process keeps its
// security session across fork and exec.
func Sample() (macsession.Observation, bool) {
	if !macsession.Supported() {
		return macsession.Observation{}, false
	}
	return macsession.Current(), true
}

// Publish publishes the session for the exact daemon just
// born. It is advisory: its failure is reported and never changes the Start,
// the sole Wait, or the start result.
func Publish(stateRoot string, pid int, session macsession.Observation) error {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	info, err := os.Lstat(base)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		// A daemon outside a private state root has no supervisor directory to describe.
		return nil
	}
	if err != nil || !info.IsDir() {
		return prooferr.Classify(fmt.Errorf("%w: private supervisor directory unavailable for runtime session record", protocol.ErrBinding), err)
	}
	// The record uses the execution target's native process observer, not the
	// birth reference, so its start token has the representation its reader
	// compares against.
	process, err := processid.ObserveNative(pid)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("observe started private daemon for runtime session record: %w", err))
	}
	if !process.Present || process.StartToken == "" {
		return fmt.Errorf("%w: started private daemon exited before its runtime session was recorded", protocol.ErrBinding)
	}
	bootID, err := bootid.Current()
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read boot identity for runtime session record: %w", err))
	}
	record := Record{Version: privateRuntimeSessionVersion, BootID: bootID, PID: pid, StartToken: process.StartToken, Session: session}
	if err = record.validate(); err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("encode private runtime session record: %w", err))
	}
	return recordfile.Replace(base, Path(stateRoot), recordfile.StagePrefix, "private runtime session", data, false)
}

func Match(stateRoot string, pid int, token string) (macsession.Observation, bool, error) {
	data, err := recordfile.Read(Path(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return macsession.Observation{}, false, nil
	}
	if err != nil {
		return macsession.Observation{}, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private runtime session record: %w", err))
	}
	var record Record
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return macsession.Observation{}, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("decode private runtime session record: %w", err))
	}
	if err = record.validate(); err != nil {
		return macsession.Observation{}, false, err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return macsession.Observation{}, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read boot identity: %w", err))
	}
	if bootid.Compare(record.BootID, bootID) != bootid.Same || record.PID != pid || record.StartToken != token {
		return macsession.Observation{}, false, nil
	}
	return record.Session, true, nil
}
