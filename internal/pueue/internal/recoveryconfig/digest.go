package recoveryconfig

import (
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/savedresolution"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// EffectiveDigest validates the alias bytes against
// their record, resolves them with the saved binding's resolution, proves the
// private paths and saved endpoint, and returns their effective-config digest.
func EffectiveDigest(stateRoot string, record recoverybinding.Record) (string, error) {
	if err := recoverybinding.Validate(stateRoot, record); err != nil {
		return "", err
	}
	data, err := recordfile.Read(record.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return "", err
	}
	return Digest(record, data)
}

// Digest validates staged bytes and committed bytes against the same record and
// saved resolution before either can supply recovery authority.
func Digest(record recoverybinding.Record, data []byte) (string, error) {
	if taskdigest.ComputeSHA256(data) != record.ConfigSHA256 {
		return "", fmt.Errorf("%w: legacy recovery config changed", protocol.ErrBinding)
	}
	pin, env, err := savedresolution.Select(record.Supervisor, nil, nil)
	if err != nil {
		return "", err
	}
	resolution, err := savedresolution.Private(pin, pin != nil, env)
	if err != nil {
		return "", err
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return "", err
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		return "", err
	}
	if err = migrationconfig.Validate(resolved, filepath.Dir(record.ConfigPath), record.Supervisor.Endpoint); err != nil {
		return "", err
	}
	return resolved.Digest()
}
