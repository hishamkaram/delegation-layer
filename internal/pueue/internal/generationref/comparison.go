package generationref

import (
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Comparison is the result of one successful comparison of the
// canonical config binding with the runtime binding.
type Comparison uint8

const (
	Equal Comparison = iota + 1
	// ConfigChanged differs only in the identity readBinding derives
	// from the config bytes and their resolution: config digest, endpoint and
	// resolved config digest. Path, executables, resolution and version match.
	ConfigChanged
	Changed
)

func Compare(current, runtime supervisorref.SupervisorRef) Comparison {
	current.ObservedVersion = runtime.ObservedVersion
	if current == runtime {
		return Equal
	}
	configOnly := runtime
	configOnly.ConfigDigest, configOnly.Endpoint, configOnly.ResolvedConfigSHA256 = current.ConfigDigest, current.Endpoint, current.ResolvedConfigSHA256
	if configOnly == current {
		return ConfigChanged
	}
	return Changed
}
