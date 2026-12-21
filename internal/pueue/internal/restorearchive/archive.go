package restorearchive

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorestream"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// Archive owns each descriptor from acquisition through the final generation
// check. Call Close even when Open fails after partial acquisition.
type Archive struct {
	pin                             taskdir.RootPin
	root, base, config, data, state *os.File
	configSource, source            Source
	configDigest, name              string
	compressed                      bool
}

func (f Archive) Close() error {
	return privatepath.CloseFiles([]*os.File{f.state, f.data, f.config, f.base, f.root})
}

func Open(ctx context.Context, pin taskdir.RootPin, expected supervisorref.SupervisorRef, resolution pathcontext.Context) (f Archive, err error) {
	f.pin = pin
	f.root, err = privatepath.Open(pin.Root())
	if err != nil {
		return f, err
	}
	if err = f.checkRoot(ctx); err != nil {
		return f, err
	}
	f.base, err = privatepath.Child(f.root, privatepath.SupervisorDirectory, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return f, err
	}
	if err = checkPrivateRestoreDirectory(ctx, f.root, f.base, privatepath.SupervisorDirectory); err != nil {
		return f, err
	}
	f.config, err = privatepath.Child(f.base, "pueue.yml", unix.O_RDONLY)
	if err != nil {
		return f, err
	}
	if f.configSource, err = privateRestoreFileSource(f.config, true); err != nil {
		return f, err
	}
	if err = f.readConfig(ctx, expected, resolution); err != nil {
		return f, err
	}
	f.name = "state.json"
	if f.compressed {
		f.name += ".gz"
	}
	f.data, err = privatepath.Child(f.base, "data", unix.O_RDONLY|unix.O_DIRECTORY)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err = checkPrivateRestoreDirectory(ctx, f.base, f.data, "data"); err != nil {
		return f, err
	}
	if err = checkPrivateRestorePartial(ctx, f.data, f.name); err != nil {
		return f, err
	}
	f.state, err = privatepath.Child(f.data, f.name, unix.O_RDONLY)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return f, nil
	}
	if err == nil {
		f.source, err = privateRestoreFileSource(f.state, false)
	}
	return f, err
}

func (f *Archive) readConfig(ctx context.Context, expected supervisorref.SupervisorRef, resolution pathcontext.Context) error {
	bytes, err := restorestream.ReadConfig(ctx, f.config)
	if err != nil {
		return err
	}
	f.configDigest = taskdigest.ComputeSHA256(bytes)
	if f.configDigest != expected.ConfigDigest || expected.ResolvedConfigSHA256 == "" {
		return protocol.ErrBinding
	}
	resolved, err := configpath.Private(bytes, filepath.Join(f.pin.Root(), privatepath.SupervisorDirectory), resolution)
	if err != nil {
		return err
	}
	digest, err := resolved.Digest()
	if err != nil {
		return err
	}
	if digest != expected.ResolvedConfigSHA256 || resolved.Endpoint() != expected.Endpoint || resolved.PueueDirectory != filepath.Join(f.pin.Root(), privatepath.SupervisorDirectory, "data") {
		return protocol.ErrBinding
	}
	f.compressed = resolved.Daemon.CompressStateFile
	return nil
}

func (f Archive) Revalidate(ctx context.Context) error {
	if err := f.checkRoot(ctx); err != nil {
		return err
	}
	if err := checkPrivateRestoreDirectory(ctx, f.root, f.base, privatepath.SupervisorDirectory); err != nil {
		return err
	}
	if err := checkPrivateRestoreFile(ctx, f.base, f.config, "pueue.yml", f.configSource, true); err != nil {
		return err
	}
	bytes, err := restorestream.ReadConfig(ctx, io.NewSectionReader(f.config, 0, protocol.MaxControlBytes+1))
	if err != nil {
		return err
	}
	if taskdigest.ComputeSHA256(bytes) != f.configDigest {
		return taskfault.ErrIdentityMismatch
	}
	if f.data == nil {
		return privateRestoreAbsent(ctx, f.base, "data")
	}
	if err = checkPrivateRestoreDirectory(ctx, f.base, f.data, "data"); err != nil {
		return err
	}
	if err = checkPrivateRestorePartial(ctx, f.data, f.name); err != nil {
		return err
	}
	if f.state == nil {
		return privateRestoreAbsent(ctx, f.data, f.name)
	}
	return checkPrivateRestoreFile(ctx, f.data, f.state, f.name, f.source, false)
}

func (f Archive) checkRoot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var held, named unix.Stat_t
	if err := unix.Fstat(int(f.root.Fd()), &held); err != nil {
		return err
	}
	if err := unix.Lstat(f.pin.Root(), &named); err != nil {
		return err
	}
	if privatestat.Check(&held, os.Geteuid(), true) != privatestat.Accepted || privatestat.Check(&named, os.Geteuid(), true) != privatestat.Accepted || uint64(held.Dev) != f.pin.Device() || uint64(held.Ino) != f.pin.Inode() || held.Dev != named.Dev || held.Ino != named.Ino {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}

func checkPrivateRestorePartial(ctx context.Context, parent *os.File, name string) error {
	err := privateRestoreAbsent(ctx, parent, name+".partial")
	if err != nil {
		return restorestream.Fault(protocol.ErrPrivateRestorePartial, err)
	}
	return nil
}

func privateRestoreAbsent(ctx context.Context, parent *os.File, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var named unix.Stat_t
	err := unix.Fstatat(int(parent.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return ctx.Err()
	}
	if err == nil {
		return taskfault.ErrIdentityMismatch
	}
	return err
}

// Read returns a zero source only for a missing selection or a failed read.
// Revalidate checks the held and named selection before the generation owner
// can accept this observation.
func (f Archive) Read(ctx context.Context, version string) (queuestatus.QueueSnapshot, Source, bool, error) {
	if f.state == nil {
		return queuestatus.QueueSnapshot{}, Source{}, false, nil
	}
	snapshot, err := restorestream.Parse(ctx, f.state, f.compressed, version)
	if err != nil {
		return queuestatus.QueueSnapshot{}, Source{}, false, err
	}
	return snapshot, f.source, true, nil
}
