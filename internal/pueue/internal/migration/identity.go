package migration

import (
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ForBinding(binding supervisorref.SupervisorRef) DaemonIdentity {
	return DaemonIdentity{
		ExecutableIdentity:   binding.ExecutableIdentity,
		Executable:           binding.DaemonExecutable,
		SHA256:               binding.DaemonSHA256,
		ConfigPath:           binding.ConfigPath,
		ConfigDigest:         binding.ConfigDigest,
		ResolvedConfigSHA256: binding.ResolvedConfigSHA256,
		Endpoint:             binding.Endpoint,
	}
}

func SameDaemon(left, right DaemonIdentity) bool {
	return left.ExecutableIdentity == right.ExecutableIdentity && left.Executable == right.Executable && left.SHA256 == right.SHA256
}

func MatchesBinding(identity DaemonIdentity, binding supervisorref.SupervisorRef) bool {
	if !SameDaemon(identity, ForBinding(binding)) {
		return false
	}
	if !LogicalIdentityPresent(identity) {
		return true
	}
	current := ForBinding(binding)
	return identity.ConfigPath == current.ConfigPath &&
		identity.ConfigDigest == current.ConfigDigest &&
		identity.ResolvedConfigSHA256 == current.ResolvedConfigSHA256 &&
		identity.Endpoint == current.Endpoint
}

func MatchesCurrent(identity, currentDaemon, currentBinding DaemonIdentity) bool {
	if !SameDaemon(identity, currentBinding) {
		return false
	}
	if !LogicalIdentityPresent(identity) {
		return true
	}
	return identity.ConfigPath == currentDaemon.ConfigPath &&
		identity.ConfigDigest == currentDaemon.ConfigDigest &&
		identity.ResolvedConfigSHA256 == currentDaemon.ResolvedConfigSHA256 &&
		identity.Endpoint == currentDaemon.Endpoint
}

func LogicalMatches(identity DaemonIdentity, binding supervisorref.SupervisorRef) bool {
	if !LogicalIdentityPresent(identity) {
		return false
	}
	current := ForBinding(binding)
	return identity.ConfigPath == current.ConfigPath &&
		identity.ConfigDigest == current.ConfigDigest &&
		identity.ResolvedConfigSHA256 == current.ResolvedConfigSHA256 &&
		identity.Endpoint == current.Endpoint
}

func Prepared(record Record) bool {
	return !record.LegacyShutdownRequested && !record.LegacyShutdownDispatched && !record.LegacyStopped
}

func Retargetable(record Record) bool {
	return record.UpgradeGeneration.OperationID == "" && Prepared(record) && record.LegacyPID == 0 && record.LegacyProcessStart == "" &&
		LogicalIdentityPresent(record.Legacy) && LogicalIdentityPresent(record.Successor)
}
