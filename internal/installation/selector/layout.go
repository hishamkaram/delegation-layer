// Package selector owns the stable paths to complete, installed release
// directories. Only a granted installation change can move the active link.
package selector

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

var (
	ErrConflict   = errors.New("installation changed or has conflicting files")
	ErrIncomplete = errors.New("the installed Delegate roles are incomplete")
)

func roles() []string { return []string{"pueue", "pueued", "delegate-run", "delegate"} }

func Link(i activation.Installation) string {
	if i.Channel == "shell" {
		return filepath.Join(i.Bin, ".delegate-current")
	}
	return i.Bin
}

func Parent(i activation.Installation) (string, error) {
	base, err := activation.Directory()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(i.Bin) || filepath.Clean(i.Bin) != i.Bin || i.Bin == "/" {
		return "", diagnostic.Destination.Wrap(ErrConflict)
	}
	switch i.Channel {
	case "npm", "homebrew":
		if i.Bin != filepath.Join(base, i.Channel, "bin") || !filepath.IsAbs(i.Source) {
			return "", diagnostic.Destination.Wrap(ErrConflict)
		}
	case "shell":
		if i.Source != "" || strings.HasPrefix(i.Bin, base+string(filepath.Separator)) || i.Bin == base {
			return "", diagnostic.Destination.Wrap(ErrConflict)
		}
	default:
		return "", diagnostic.Destination.Wrap(ErrConflict)
	}
	return filepath.Join(base, i.Channel, "releases"), nil
}

type Identity struct {
	Dev   uint64 `json:"device"`
	Inode uint64 `json:"inode"`
}

func identity(path string) (Identity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if pathstate.OnlyMissing(err) {
			return Identity{}, diagnostic.RoleMissing.Wrap(err)
		}
		return Identity{}, diagnostic.RoleRead.Wrap(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !ok:
		return Identity{}, diagnostic.RoleRead.Wrap(ErrConflict)
	case !info.Mode().IsRegular():
		return Identity{}, diagnostic.RoleKind.Wrap(ErrConflict)
	case int(stat.Uid) != os.Geteuid():
		return Identity{}, diagnostic.RoleOwner.Wrap(ErrConflict)
	case info.Mode().Perm()&0o022 != 0:
		return Identity{}, diagnostic.RoleMode.Wrap(ErrConflict)
	case info.Mode().Perm()&0o111 == 0:
		return Identity{}, diagnostic.RoleExec.Wrap(ErrConflict)
	}
	return Identity{Dev: uint64(stat.Dev), Inode: uint64(stat.Ino)}, nil
}

type Layout struct {
	External   bool       `json:"external,omitempty"`
	Supervisor string     `json:"supervisor,omitempty"`
	Previous   string     `json:"previous,omitempty"`
	Loose      []Identity `json:"loose,omitempty"`
}

// Inspect accepts an empty destination, the exact selected directory, or
// the complete loose shell layout used before atomic upgrades.
func Inspect(i activation.Installation) (Layout, error) {
	parent, err := Parent(i)
	if err != nil {
		return Layout{}, err
	}
	target, err := os.Readlink(Link(i))
	if err == nil {
		if filepath.Dir(target) != parent || target != filepath.Clean(target) {
			return Layout{}, diagnostic.Link.Wrap(ErrConflict)
		}
		if err = Verify(target); err != nil {
			return Layout{}, err
		}
		for _, role := range roles() {
			actual, locateErr := verifiedexec.LocatePath(filepath.Join(i.Bin, role))
			want, resolveErr := verifiedexec.LocatePath(filepath.Join(target, role))
			if locateErr != nil || resolveErr != nil || actual != want {
				return Layout{}, failedCheck(role, string(diagnostic.RoleLink), diagnostic.RoleLink.Wrap(errors.Join(ErrConflict, locateErr, resolveErr)))
			}
		}
		return Layout{Previous: target}, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Layout{}, diagnostic.Link.Wrap(errors.Join(ErrConflict, err))
	}
	return looseLayout(i)
}

func looseLayout(i activation.Installation) (Layout, error) {
	var loose []Identity
	var missing []string
	for _, role := range roles() {
		id, idErr := identity(filepath.Join(i.Bin, role))
		if pathstate.OnlyMissing(idErr) {
			missing = append(missing, role)
			continue
		}
		if idErr != nil || i.Channel != "shell" {
			return Layout{}, failedCheck(role, RoleInvalid, diagnostic.Link.Wrap(errors.Join(ErrConflict, idErr)))
		}
		loose = append(loose, id)
	}
	if len(loose) == 0 {
		return Layout{}, nil
	}
	if len(loose) != len(roles()) {
		return Layout{}, failedCheck(strings.Join(missing, ", "), string(diagnostic.Partial), diagnostic.Partial.Wrap(ErrIncomplete))
	}
	return Layout{Previous: i.Bin, Loose: loose}, nil
}

func Verify(dir string) error {
	return (Layout{Previous: dir}).verify()
}

func (l Layout) verify() error {
	for _, dir := range []string{l.Previous, l.SupervisorDir()} {
		d, err := os.Lstat(dir)
		if err != nil || !d.IsDir() {
			code := diagnostic.DirectoryKind
			if pathstate.OnlyMissing(err) {
				code = diagnostic.ReleaseDir
			}
			return code.Wrap(errors.Join(ErrIncomplete, err))
		}
	}
	for _, role := range roles() {
		if _, err := identity(l.rolePath(role)); err != nil {
			return failedCheck(role, RoleInvalid, errors.Join(ErrIncomplete, err))
		}
	}
	return nil
}

func Prepare(i activation.Installation) (string, error) {
	parent, err := Parent(i)
	if err != nil {
		return "", err
	}
	for _, dir := range []string{filepath.Dir(parent), parent, filepath.Dir(Link(i))} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		info, statErr := os.Lstat(dir)
		if statErr != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			if statErr != nil {
				return "", diagnostic.Prepare.Wrap(errors.Join(ErrConflict, statErr))
			}
			return "", diagnostic.UnsafeDir.Wrap(ErrConflict)
		}
		if err = diskbarrier.SyncDirectoryEntry(dir); err != nil {
			return "", err
		}
	}
	// Verify the exact destination filesystem permits symlink publication.
	return parent, stageLink(filepath.Dir(Link(i)), parent, "")
}
