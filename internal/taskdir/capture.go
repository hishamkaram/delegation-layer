package taskdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/capturesnapshot"

	"golang.org/x/sys/unix"
)

var errNativeOutputAbsent = errors.New("optional native output file absent")

// ImportOutputArtifacts is called by execution only after observed process
// termination and both stream EOFs. The declared writer contract requires no
// output writer to survive that boundary. Snapshot checks below detect faults.
func (td *TaskDir) ImportOutputArtifacts() (resultErr error) {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	if state.sealed || state.poisoned != nil || state.activeWriters != 0 || !state.filesPrepared || state.artifactsImported {
		state.mu.Unlock()
		return task.ErrEvidenceFault
	}
	state.activeWriters++ // fences Seal and lease release throughout import
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		state.activeWriters--
		state.artifactsImported = resultErr == nil
		state.poisoned = errors.Join(state.poisoned, resultErr)
		state.mu.Unlock()
	}()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	for _, output := range meta.OutputArtifacts {
		if err := td.importOutput(output.Name); err != nil {
			// An unproven import is uncertain durability, not an evidence fault.
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
	}
	return nil
}

func (td *TaskDir) importOutput(name string) error {
	// Validate the directory independently: its disappearance is never an
	// optional file absence.
	dir, err := td.store.openDir(filepath.Join(td.Dir, "provider-output"))
	if err != nil {
		return err
	}
	if err = dir.Close(); err != nil {
		return err
	}
	f, err := td.openNativeOutput(name)
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, errNativeOutputAbsent) }) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	r := capturesnapshot.New(info, f, func() (*os.File, error) { return td.openNativeOutput(name) })
	_, cleanup, err := td.store.stageReader(filepath.Join(td.Dir, "raw"), name, r, td.store.faultInjector)
	return errors.Join(err, cleanup, f.Close())
}

// openNativeOutput accepts native file permissions inside a verified private
// 0700 directory chain, regardless of the caller's umask. It never follows links
// or accepts another owner or an inode reachable through additional hard links.
// Imported protocol evidence always uses the core's stricter 0600 mode.
func (td *TaskDir) openNativeOutput(name string) (*os.File, error) {
	dir, err := td.store.openDir(filepath.Join(td.Dir, "provider-output"))
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("native output directory unavailable: %w", err))
	}
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if task.RecordAbsent(err) {
		err = errNativeOutputAbsent
	}
	if err != nil {
		return privatefile.FinishOpen(dir, nil, err)
	}
	f := os.NewFile(uintptr(fd), filepath.Join(td.Dir, "provider-output", name))
	var st unix.Stat_t
	info, statErr := f.Stat()
	err = errors.Join(statErr, unix.Fstat(fd, &st))
	if err == nil && (!info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1) {
		err = task.ErrEvidenceFault
	}
	return privatefile.FinishOpen(dir, f, err)
}
