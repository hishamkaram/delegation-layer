package recoveryalias

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Matches compares a validated alias's logical identity
// with the supplied supervisor. It does not compare daemon provenance: a
// completed same-logical migration can leave a matching historical alias.
// This match alone does not authorize alias retirement.
func Matches(stateRoot string, supervisor supervisorref.SupervisorRef) (bool, error) {
	record, found, err := recoveryconfig.ReadBinding(stateRoot)
	if err != nil || !found {
		return false, err
	}
	return supervisorref.SameSupervisorIdentity(record.Supervisor, supervisor), nil
}

// Present reports whether a validated legacy recovery
// alias exists for the state root. Callers use this to avoid starting a
// successor merely to retire an already-absent alias.
func Present(stateRoot string) (bool, error) {
	_, found, err := recoveryconfig.ReadBinding(stateRoot)
	return found, err
}

// Unfinished reports the recovery alias state that
// ordinary private completion refuses, so a caller can refuse it before it
// starts or publishes a generation.
func Unfinished(stateRoot string) (bool, error) {
	var facts generationphase.Facts
	_, facts.AliasPresent, facts.AliasErr = recoveryconfig.ReadAlias(stateRoot)
	facts.AliasPublishing, facts.AliasPublicationErr = recoveryconfig.ObservationConflict(stateRoot, facts.AliasPresent)
	return facts.RecoveryAliasUnfinished()
}

// Read returns the immediate legacy supervisor retained
// for queued work. Callers use this identity when a state root has gone through
// more than one migration generation; the durable alias is the authoritative
// predecessor for cleanup and continuation recovery.
func Read(stateRoot string) (supervisorref.SupervisorRef, bool, error) {
	record, found, err := recoveryconfig.ReadBinding(stateRoot)
	if err != nil || !found {
		return supervisorref.SupervisorRef{}, found, err
	}
	return record.Supervisor, true, nil
}
