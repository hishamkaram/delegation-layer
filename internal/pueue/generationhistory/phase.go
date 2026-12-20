package generationhistory

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
)

// PrivateMigrationPhase is a passive projection of the migration owner's
// validated journal. It grants no transition or launch authority.
type PrivateMigrationPhase string

const (
	PrivateMigrationAccepted                      PrivateMigrationPhase = "accepted"
	PrivateMigrationPredecessorShutdownRequested  PrivateMigrationPhase = "predecessor_shutdown_requested"
	PrivateMigrationPredecessorShutdownDispatched PrivateMigrationPhase = "predecessor_shutdown_dispatched"
	PrivateMigrationPredecessorStopped            PrivateMigrationPhase = "predecessor_stopped"
)

// ObservePrivateMigrationPhase reads only the existing migration journal. A
// caller making a stable decision retains its existing SH or EX generation
// lease; this observer creates no lock or state itself.
func ObservePrivateMigrationPhase(stateRoot string) (PrivateMigrationPhase, bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return "", false, protocol.ErrConfiguration
	}
	record, found, err := migrationjournal.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil {
		return "", false, recoveryfault.Migration("state_unreadable", err)
	}
	if !found {
		return "", false, nil
	}
	switch {
	case record.LegacyStopped:
		return PrivateMigrationPredecessorStopped, true, nil
	case record.LegacyShutdownDispatched:
		return PrivateMigrationPredecessorShutdownDispatched, true, nil
	case record.LegacyShutdownRequested:
		return PrivateMigrationPredecessorShutdownRequested, true, nil
	default:
		return PrivateMigrationAccepted, true, nil
	}
}

// Pending reports whether a validated explicit
// migration journal is present for the state root. Callers use this only to
// select the crash-recovery path before applying endpoint reachability guards;
// MigratePrivateSupervisorWithLock remains the authority that resumes it.
func Pending(stateRoot string) (bool, error) {
	_, found, err := ObservePrivateMigrationPhase(stateRoot)
	return found, err
}
