package gatewayservice

import (
	"bytes"
	"context"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

// RuntimePATH snapshots the explicit configuration from the fully validated
// managed definition. A foreign or unreadable definition is never a fallback.
func (m *Manager) RuntimePATH(ctx context.Context) (path string, found bool, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		data, present, err := m.readUnitDefinition()
		found = present
		if err != nil || !present {
			return err
		}
		path, err = servicedef.InstalledPath(m.config.Platform, data)
		return err
	})
	return path, found, resultErr
}

// The installed file owns PATH. Recover only that value, then use the sole
// renderer to verify every byte of the complete saved service definition.
func (m *Manager) verifyDefinition(data []byte) error {
	path, err := servicedef.InstalledPath(m.config.Platform, data)
	if err != nil || !servicedef.ValidPath(path) {
		return servicedef.ErrForeignService
	}
	installed := m.config
	installed.Path = path
	expected, err := servicedef.Render(installed.definition(), m.name)
	if err != nil || !bytes.Equal(data, expected) {
		return servicedef.ErrForeignService
	}
	return nil
}
