package gatewayservice

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/stagecommit"

	"github.com/hishamkaram/delegation-layer/internal/config"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"golang.org/x/sys/unix"
)

func (m *Manager) unitPath() string { return filepath.Join(m.config.Directory, m.filename) }

func (m *Manager) checkServiceDirectory() error {
	canonical, err := config.CanonicalizePath(m.config.Directory)
	if err != nil || canonical != m.config.Directory {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	info, err := os.Lstat(m.config.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return privatemode.Directory(info, m.config.UID, false)
}

func (m *Manager) readUnit() (bool, error) {
	_, present, err := m.readUnitDefinition()
	return present, err
}

func (m *Manager) readUnitDefinition() (data []byte, present bool, resultErr error) {
	if err := m.checkServiceDirectory(); err != nil {
		return nil, false, err
	}
	directory, err := os.OpenRoot(m.config.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	before, err := directory.Lstat(m.filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err = privatemode.Unit(before, m.config.UID); err != nil {
		return nil, true, err
	}
	file, err := directory.OpenFile(m.filename, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, true, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		return nil, true, errors.Join(servicedef.ErrForeignService, err)
	}
	data, err = io.ReadAll(io.LimitReader(file, servicedef.MaxBytes+1))
	if err != nil {
		return nil, true, err
	}
	return data, true, m.verifyDefinition(data)
}

func (m *Manager) installUnit() error { return m.publishUnit(nil) }

func (m *Manager) publishUnit(previous *Manager) (resultErr error) {
	if !servicedef.ValidPath(m.config.Path) || len(m.rendered) == 0 {
		return servicedef.ErrConfiguration
	}
	if err := m.checkServiceDirectory(); err != nil {
		return err
	}
	if err := os.MkdirAll(m.config.Directory, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(m.config.Directory)
	if err != nil {
		return err
	}
	if err = privatemode.Directory(info, m.config.UID, false); err != nil {
		return err
	}
	directory, err := os.OpenRoot(m.config.Directory)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	held, err := directory.Open(".")
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, held.Close()) }()
	stage := "." + m.filename + ".installing"
	if err = removeUnpublishedStage(directory, held, stage, m.config.UID); err != nil {
		return err
	}
	file, err := directory.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, removeUnpublishedStage(directory, held, stage, m.config.UID))
	}()
	_, writeErr := file.Write(m.rendered)
	resultErr = errors.Join(writeErr, diskbarrier.BarrierFile(file), file.Close())
	if resultErr != nil {
		return resultErr
	}
	if previous == nil {
		// Initial publication must never overwrite an existing unit.
		err = stagecommit.NoReplace(int(held.Fd()), stage, m.filename)
	} else {
		// Handover holds the profile lock and revalidates the complete
		// predecessor (including PATH) just before atomic replacement.
		if err = previous.requireUnit(); err != nil {
			return err
		}
		err = directory.Rename(stage, m.filename)
	}
	if err != nil {
		return err
	}
	return m.barrierInstalledUnit()
}

func removeUnpublishedStage(directory *os.Root, held *os.File, name string, uid int) error {
	info, err := directory.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = privatemode.Unit(info, uid); err != nil {
		return err
	}
	if err = directory.Remove(name); err != nil {
		return err
	}
	return diskbarrier.BarrierFile(held)
}

// removed records only a successful owned unlink, not durable absence. The
// caller must reconcile the manager cache even if the following barrier fails.
func (m *Manager) removeUnit() (removed bool, resultErr error) {
	present, err := m.readUnit()
	if err != nil {
		return false, err
	}
	if !present {
		return false, servicedef.ErrForeignService
	}
	if err = os.Remove(m.unitPath()); err != nil {
		return false, err
	}
	return true, m.barrierUnitAbsence()
}
