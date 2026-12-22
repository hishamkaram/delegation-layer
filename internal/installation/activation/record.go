package activation

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

const name = "activation.json"

func Directory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", ErrInvalid
	}
	return filepath.Join(home, ".local", "share", "delegation-layer", "installations"), nil
}

func private(path string, dir bool) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || fi.Mode().Perm()&0o077 != 0 || fi.IsDir() != dir || (!dir && (!fi.Mode().IsRegular() || stat.Nlink != 1)) {
		return diagnostic.StateUnsafe.Wrap(ErrInvalid)
	}
	return nil
}

// Read never creates directories or locks. A missing record means that no
// installation is managed. A damaged or unreadable one cannot authorize work.
func Read() (State, error) {
	d, err := Directory()
	if err != nil {
		return State{}, diagnostic.StateRead.Wrap(err)
	}
	s, err := read(d)
	return s, diagnostic.StateRead.Wrap(err)
}

func read(d string) (State, error) {
	p := filepath.Join(d, name)
	if err := private(p, false); err != nil {
		if pathstate.OnlyMissing(err) {
			return State{Schema: 1}, nil
		}
		return State{}, err
	}
	if err := private(d, true); err != nil {
		return State{}, err
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return State{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, controlrecord.MaxControlRecordSize+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return State{}, err
	}
	var state State
	if err = controlrecord.DecodeStrict(data, &state); err != nil {
		return State{}, diagnostic.StateInvalid.Wrap(ErrInvalid)
	}
	if err = state.validate(); err != nil {
		return State{}, diagnostic.StateInvalid.Wrap(err)
	}
	return state, nil
}

// Pending does not require taking the coordinator lease from a paused service.
func Pending(root string) (bool, error) {
	state, err := Read()
	if err != nil {
		return false, err
	}
	return state.ForRoot(root).Paused(), nil
}

func Selected(root string) (string, error) {
	state, err := Read()
	if err != nil {
		return "", err
	}
	i, ok := state.Binding(root)
	if !ok {
		return "", nil
	}
	return filepath.EvalSymlinks(filepath.Join(i.Bin, "delegate"))
}

// Lease spans the whole operation, outside any per-root bootstrap lease.
// Readers must never wait for it while handling a coordination request.
type Lease struct {
	dir   string
	state State
}

func (l *Lease) Active() bool { return l != nil && l.dir != "" }

func (l *Lease) Snapshot() State { return clone(l.state) }

func clone(s State) State {
	s.Defaults = slices.Clone(s.Defaults)
	s.Bindings = slices.Clone(s.Bindings)
	for i := range s.Bindings {
		s.Bindings[i].Profiles = slices.Clone(s.Bindings[i].Profiles)
	}
	if s.Change != nil {
		c := *s.Change
		c.Plan = slices.Clone(c.Plan)
		c.Roots = slices.Clone(c.Roots)
		s.Change = &c
	}
	return s
}

func WithLease(ctx context.Context, run func(*Lease) error) (result error) {
	dir, err := Directory()
	if err != nil {
		return diagnostic.StateRead.Wrap(err)
	}
	lock, err := filelease.OpenLockFileContext(ctx, filepath.Join(dir, "upgrade.lock"), filelease.LockLevelNone)
	if err != nil {
		return diagnostic.Lock.Wrap(err)
	}
	defer func() { result = errors.Join(result, diagnostic.LockClose.Wrap(lock.Close())) }()
	if err = private(dir, true); err != nil {
		return diagnostic.StateRead.Wrap(err)
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		return diagnostic.Lock.Wrap(errors.Join(ErrConflict, err))
	}
	s, err := read(dir)
	if err != nil {
		return diagnostic.StateRead.Wrap(err)
	}
	// Repair a rename whose writer did not finish its directory barrier.
	if err = diskbarrier.Directory(dir); err != nil {
		return diagnostic.StateSave.Wrap(err)
	}
	l := &Lease{dir: dir, state: s}
	defer func() { l.dir = "" }()
	return run(l)
}

// Save publishes the whole decision, including immutable request identity
// and producer snapshots. On error only a fresh observation can authorize work.
func (l *Lease) Save(s State) (result error) {
	defer func() { result = diagnostic.StateSave.Wrap(result) }()
	if !l.Active() || s.validate() != nil {
		return ErrInvalid
	}
	if !transition(l.state.Change, s.Change) {
		return ErrConflict
	}
	data, err := controlrecord.MarshalCanonical(s)
	if err != nil {
		return err
	}
	if len(data) > controlrecord.MaxControlRecordSize {
		return controlrecord.ErrControlRecordTooBig
	}
	if err = l.publish(data); err != nil {
		l.dir = ""
		return err
	}
	l.state = clone(s)
	return nil
}

func transition(old, next *Change) bool {
	if old == nil {
		return next == nil || next.Phase == Preparing || next.Phase == Offered
	}
	if next == nil {
		return !old.Paused()
	}
	if old.Operation != next.Operation || old.Installation != next.Installation || !slices.Equal(old.Roots, next.Roots) || old.Target != next.Target {
		return false
	}
	return allowed(old.Phase, next.Phase)
}

func allowed(from, to Phase) bool {
	return from == to ||
		from == Offered && to == Preparing ||
		from == Preparing && (to == Granted || to == Restoring) ||
		from == Granted && to == Resuming ||
		from == Restoring && to == Returning
}

func (l *Lease) publish(data []byte) (result error) {
	dir, err := os.OpenRoot(l.dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	f, stage, err := staged.Create(dir, ".activation-"+rand.Text())
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, stage.Cleanup()) }()
	_, err = f.Write(data)
	if err == nil {
		err = diskbarrier.BarrierFile(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = stage.Rename(name); err != nil {
		return err
	}
	return diskbarrier.Directory(l.dir)
}
