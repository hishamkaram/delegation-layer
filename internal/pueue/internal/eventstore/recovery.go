package eventstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventcodec"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

func Inbox(base string) (map[int64]struct{}, error) {
	ids := make(map[int64]struct{})
	directory, present, err := privateTerminalEventExistingDirectory(base)
	if err != nil || !present {
		return ids, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("%w: read private terminal event inbox: %w", protocol.ErrConfiguration, err)
	}
	for _, entry := range entries {
		if strayfile.ForeignName(entry.Name()) && entry.Type().IsRegular() {
			continue
		}
		id, entryErr := eventcodec.ID(entry.Name())
		if entryErr != nil {
			return nil, entryErr
		}
		_, found, readErr := Read(base, id)
		if readErr != nil {
			return nil, readErr
		}
		if !found {
			return nil, fmt.Errorf("%w: private terminal event disappeared during locked read", protocol.ErrBinding)
		}
		ids[id] = struct{}{}
	}
	return ids, nil
}

// RecoverStages removes only publisher-owned temporary
// records after validating their reserved random name and file shape. Stages
// are never authority: committed ticket and event records retain their strict
// name and payload validation. The caller holds the terminal-event mutation
// lock, so a stage cannot still belong to an active publisher.
func RecoverStages(base string) error {
	for _, name := range []string{TicketDir, RecordDir} {
		if err := recoverPrivateTerminalEventDirectoryStages(base, name); err != nil {
			return err
		}
	}
	return nil
}

func recoverPrivateTerminalEventDirectoryStages(base, name string) error {
	directory, present, err := privateTerminalEventExistingNamedDirectory(base, name)
	if err != nil || !present {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return fmt.Errorf("%w: read private terminal event directory: %w", protocol.ErrConfiguration, err)
	}
	stages := make([]string, 0)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), recordfile.StagePrefix) {
			continue
		}
		if err = validatePrivateTerminalEventStage(name, directory, entry.Name()); err != nil {
			return err
		}
		stages = append(stages, filepath.Join(directory, entry.Name()))
	}
	for _, stage := range stages {
		if err = os.Remove(stage); err != nil {
			return fmt.Errorf("%w: remove private terminal event stage: %w", protocol.ErrConfiguration, err)
		}
	}
	if len(stages) == 0 {
		return nil
	}
	return recordfile.SyncDirectory(directory)
}

func validatePrivateTerminalEventStage(directory, parent, name string) error {
	if directory != TicketDir && directory != RecordDir {
		return protocol.ErrConfiguration
	}
	if recordid.ValidateTaskID(strings.TrimPrefix(name, recordfile.StagePrefix)) != nil {
		return fmt.Errorf("%w: invalid private terminal event stage %q", protocol.ErrBinding, name)
	}
	stagePath := filepath.Join(parent, name)
	info, err := os.Lstat(stagePath)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect private terminal event stage: %w", err))
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o177 != 0 {
		return fmt.Errorf("%w: invalid private terminal event stage %q", protocol.ErrBinding, name)
	}
	return nil
}

func privateTerminalEventExistingDirectory(base string) (string, bool, error) {
	return privateTerminalEventExistingNamedDirectory(base, RecordDir)
}

func privateTerminalEventExistingNamedDirectory(base, name string) (string, bool, error) {
	if name != TicketDir && name != RecordDir {
		return "", false, protocol.ErrConfiguration
	}
	directory := filepath.Join(base, name)
	if err := privatepath.RejectSymlinks(directory); err != nil {
		return "", false, err
	}
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return directory, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("%w: inspect private terminal event inbox: %w", protocol.ErrConfiguration, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return "", false, protocol.ErrConfiguration
	}
	return directory, true, nil
}
