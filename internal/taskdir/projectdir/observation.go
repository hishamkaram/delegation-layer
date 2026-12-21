package projectdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

func Observe(ctx context.Context, path string) (identity taskdirectory.DirectoryIdentity, resultErr error) {
	if ctx == nil {
		return identity, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return identity, err
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return identity, err
	}
	if !filepath.IsAbs(canonical) {
		return identity, taskfault.ErrIdentityMismatch
	}
	directory, err := os.OpenRoot(canonical)
	if err != nil {
		return identity, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	file, err := directory.Open(".")
	if err != nil {
		return identity, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	var held, visible unix.Stat_t
	if err = unix.Fstat(int(file.Fd()), &held); err != nil {
		return identity, err
	}
	if err = unix.Stat(canonical, &visible); err != nil {
		return identity, err
	}
	if held.Mode&unix.S_IFMT != unix.S_IFDIR || held.Ino == 0 || held.Dev != visible.Dev || held.Ino != visible.Ino {
		return identity, taskfault.ErrIdentityMismatch
	}
	return taskdirectory.DirectoryIdentity{Path: canonical, Device: uint64(held.Dev), Inode: uint64(held.Ino)}, ctx.Err()
}

// ObservePath approves the current canonical pathname. Physical
// metadata is observed for acquisition consistency, never saved as authority.
func ObservePath(ctx context.Context, path string) (taskdirectory.DirectoryIdentity, error) {
	observed, err := Observe(ctx, path)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	identity := taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: observed.Path}
	if !utf8.ValidString(observed.Path) {
		identity.Kind = taskdirectory.BytePathDirectoryBinding
	}
	if err = identity.Validate(); err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	return identity, nil
}

// ResolveToken validates the locally pinned opaque token through
// the current directory owner, including when no task request yet exists.
func ResolveToken(ctx context.Context, token string) (taskdirectory.DirectoryIdentity, error) {
	project, err := projecttoken.Parse(token)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	actual, err := Observe(ctx, project.Path)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	if !project.MatchesObservation(actual) {
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	return project, nil
}
