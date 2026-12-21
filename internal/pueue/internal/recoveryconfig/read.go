package recoveryconfig

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ReadBinding(stateRoot string) (recoverybinding.Record, bool, error) {
	alias, found, err := ReadAlias(stateRoot)
	return alias.Record, found, err
}

func ReadAlias(stateRoot string) (recoverybinding.Alias, bool, error) {
	record, found, err := recoverybinding.Read(stateRoot)
	if err != nil || !found {
		return recoverybinding.Alias{Record: record}, found, err
	}
	effective, err := EffectiveDigest(stateRoot, record)
	if err != nil {
		return recoverybinding.Alias{Record: record}, false, err
	}
	return recoverybinding.Alias{Record: record, EffectiveSHA256: effective}, true, nil
}

func RuntimeMatchesPublished(stateRoot string, runtime, published supervisorref.SupervisorRef) (bool, error) {
	alias, found, err := ReadAlias(stateRoot)
	if err != nil || !found {
		return false, err
	}
	record := alias.Record
	if runtime.ConfigPath != record.ConfigPath || runtime.ConfigDigest != record.ConfigSHA256 || runtime.ResolvedConfigSHA256 != alias.EffectiveSHA256 {
		return false, nil
	}
	// The runtime reads the validated alias's own bytes, whose effective
	// config is proven above. The alias may hold a reserialized copy, so only
	// after that proof do its path and byte digest stand for the saved
	// original; daemon provenance stays distinct from the logical endpoint.
	runtime.ConfigPath, runtime.ConfigDigest = record.Supervisor.ConfigPath, record.Supervisor.ConfigDigest
	return supervisorref.SameSupervisorIdentity(record.Supervisor, published) && supervisorref.SameSupervisorIdentity(runtime, published), nil
}
