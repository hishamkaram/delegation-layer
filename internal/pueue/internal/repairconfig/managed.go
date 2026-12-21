package repairconfig

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/repaireditor"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Managed(base, source, digest, editor string) (string, error) {
	canonical, err := installedpath.Canonical(editor)
	if err != nil || canonical != editor {
		return "", errors.Join(protocol.ErrConfiguration, err)
	}
	data, err := recordfile.Read(source, protocol.MaxControlBytes)
	if err != nil {
		return "", err
	}
	if taskdigest.ComputeSHA256(data) != digest {
		return "", protocol.ErrBinding
	}
	config, err := repaireditor.Config(data, editor)
	if err != nil {
		return "", err
	}
	path := filepath.Join(base, "pueue-repair-"+taskdigest.ComputeSHA256(config)+".yml")
	if err = recordfile.Publish(base, path, config); err != nil {
		return "", fmt.Errorf("publish repair config: %w", err)
	}
	return path, nil
}
