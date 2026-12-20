package repairconfig

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Legacy(base, sourceConfigPath, expectedDigest string) (string, error) {
	data, err := recordfile.Read(sourceConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return "", err
	}
	if taskdigest.ComputeSHA256(data) != expectedDigest {
		return "", protocol.ErrBinding
	}
	config, err := protocolconfig.ConfigWithFileEditMode(data)
	if err != nil {
		return "", err
	}
	path := filepath.Join(base, "pueue-edit.yml")
	if err = recordfile.Publish(base, path, config); err != nil {
		return "", err
	}
	return path, nil
}
