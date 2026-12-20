package eventstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventcodec"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
)

const (
	LockName  = "terminal-events.lock"
	TicketDir = "terminal-event-tickets"
	RecordDir = "terminal-events"
)

func Base(stateRoot string) (string, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot || !supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) {
		return "", protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		return "", err
	}
	return base, nil
}

// ExistingBase verifies the already-published private
// supervisor directory without creating any state. Pueue invokes the callback
// for every task, including legacy rows without tickets. Keeping the no-ticket
// path free of directory creation and locking avoids manufacturing callback
// state while observing an unclassified row.
func ExistingBase(stateRoot string) (string, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot || !supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) {
		return "", protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := privatepath.RejectSymlinks(base); err != nil {
		return "", err
	}
	info, err := os.Lstat(base)
	if err != nil {
		return "", fmt.Errorf("%w: inspect private terminal event base: %w", protocol.ErrConfiguration, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return "", protocol.ErrConfiguration
	}
	return base, nil
}

func privateTerminalEventPath(base, directory string, id int64) (string, error) {
	name, err := eventcodec.Name(id)
	if err != nil {
		return "", err
	}
	if directory != TicketDir && directory != RecordDir {
		return "", protocol.ErrConfiguration
	}
	return filepath.Join(base, directory, name), nil
}

func ensurePrivateTerminalEventDirectory(base, name string) (string, error) {
	if name != TicketDir && name != RecordDir {
		return "", protocol.ErrConfiguration
	}
	directory := filepath.Join(base, name)
	if err := privatepath.RejectSymlinks(directory); err != nil {
		return "", err
	}
	created := false
	if err := os.Mkdir(directory, 0o700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("%w: create private terminal event directory: %w", protocol.ErrConfiguration, err)
		}
	} else {
		created = true
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return "", fmt.Errorf("%w: inspect private terminal event directory: %w", protocol.ErrConfiguration, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return "", protocol.ErrConfiguration
	}
	if created {
		if err = recordfile.SyncDirectory(filepath.Dir(directory)); err != nil {
			return "", err
		}
	}
	return directory, nil
}
