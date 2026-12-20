package prooffixture

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// Track the directory, not just the fact that some barrier ran. A task
// directory barrier cannot prove a link in its stop subdirectory.
type DirectoryTrace struct {
	faultfixture.BaseFaultInjector
	Dirs []string
	Fail error
	Pass int
}

func (p *DirectoryTrace) OnPostLinkDirBarrier(name string) error {
	return p.OnDirBarrier(filepath.Dir(name))
}

func (p *DirectoryTrace) OnDirBarrier(dir string) error {
	p.Dirs = append(p.Dirs, dir)
	if len(p.Dirs) <= p.Pass {
		return nil
	}
	return p.Fail
}

func (probe *DirectoryTrace) RequireRefusal(t *testing.T, dirs []string, want error, read func() error) {
	t.Helper()
	for i := range dirs {
		probe.Fail, probe.Pass, probe.Dirs = syscall.EIO, i, nil
		err := read()
		var fact *controlfact.ControlFactError
		if !slices.Equal(probe.Dirs, dirs[:i+1]) || !errors.Is(err, prooferr.ErrUncertainDurability) ||
			!errors.Is(err, syscall.EIO) || errors.As(err, &fact) || recordfault.ContentFailed(err) {
			t.Errorf("unproven refusal = %v, proofs = %v, want only uncertainty and EIO from %s", err, probe.Dirs, dirs[i])
		}
		causeassert.CheckAbsent(t, dirs[i], err, want, task.ErrInvariantFault, os.ErrNotExist, syscall.ELOOP)
		probe.Fail, probe.Dirs = nil, nil
		err = read()
		if !slices.Equal(probe.Dirs, dirs) || !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Errorf("proven retry = %v, proofs = %v, want %v after proving %v", err, probe.Dirs, want, dirs)
		}
	}
}
