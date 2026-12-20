package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchargument"
	"golang.org/x/sys/unix"
)

// PrepareLaunchFiles materializes only admitted, non-secret configuration and
// assigns fresh native output paths. It requires the consumed runner permit;
// no adapter receives a storage handle or chooses a filesystem destination.
func (td *TaskDir) PrepareLaunchFiles(arguments []string) (_ []string, resultErr error) {
	state, err := td.ownedRunner()
	if err != nil {
		return nil, err
	}
	defer state.mu.Unlock()
	if state.sealed || state.poisoned != nil || state.filesPrepared {
		return nil, task.ErrEvidenceFault
	}
	state.filesPrepared = true
	defer func() { state.poisoned = errors.Join(state.poisoned, resultErr) }()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return nil, err
	}
	args := append([]string(nil), arguments...)
	if err = td.materializeInputs(meta.InputFiles, args); err != nil {
		return nil, err
	}
	if len(meta.OutputArtifacts) > 0 {
		if err = td.createLaunchDirectory("provider-output"); err != nil {
			return nil, err
		}
	}
	for _, output := range meta.OutputArtifacts {
		if err = launchargument.Bind(args, output.ArgumentIndex, filepath.Join(td.Dir, "provider-output", output.Name)); err != nil {
			return nil, err
		}
	}
	return args, nil
}

func (td *TaskDir) createLaunchDirectory(name string) error {
	dir, err := td.store.openDir(td.Dir)
	if err != nil {
		return err
	}
	err = unix.Mkdirat(int(dir.Fd()), name, 0o700)
	err = errors.Join(err, dir.Close())
	if err != nil {
		return err // EEXIST is a fault, never reuse native staging.
	}
	return td.store.barrierDirectoryEntry(filepath.Join(td.Dir, name), td.Dir, td.store.faultInjector)
}

func (td *TaskDir) materializeInputs(inputs []launchfiles.InputFile, args []string) error {
	if len(inputs) == 0 {
		return nil
	}
	if err := td.createLaunchDirectory("provider-input"); err != nil {
		return err
	}
	dir := filepath.Join(td.Dir, "provider-input")
	for _, input := range inputs {
		if err := launchargument.Bind(args, input.ArgumentIndex, filepath.Join(dir, input.Name)); err != nil {
			return err
		}
		_, cleanup, err := td.store.stageAndCommit(dir, input.Name, []byte(input.Content), td.store.faultInjector)
		if err = errors.Join(err, cleanup); err != nil {
			return err
		}
	}
	return nil
}
