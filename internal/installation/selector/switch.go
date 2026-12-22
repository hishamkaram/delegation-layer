package selector

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

// Switch re-observes the selected link. Replaying a committed grant may
// finish a legacy handoff, but cannot select a different release.
func Switch(l *activation.Lease, before Layout) error {
	if !l.Active() {
		return activation.ErrConflict
	}
	change := l.Snapshot().Change
	if change == nil || change.Phase != activation.Granted {
		return activation.ErrConflict
	}
	i := change.Installation
	parent, err := Parent(i)
	if err != nil || filepath.Dir(change.Target) != parent {
		return errors.Join(ErrConflict, err)
	}
	if err = Verify(change.Target); err != nil {
		return err
	}
	if err = point(change, before); err != nil {
		return err
	}

	if i.Channel == "shell" {
		if err = publishRoles(i, before); err != nil {
			return err
		}
	}
	after, err := Inspect(i)
	if err != nil || after.Previous != change.Target {
		return errors.Join(ErrConflict, err)
	}
	return nil
}

func point(change *activation.Change, before Layout) error {
	link := Link(change.Installation)
	current, err := os.Readlink(link)
	switch {
	case err == nil && current == change.Target:
	// Grant may already have been applied.
	case errors.Is(err, os.ErrNotExist) && (before.Previous == "" || len(before.Loose) > 0):
		if err = os.Symlink(change.Target, link); err != nil {
			return err
		}
	case err == nil && current == before.Previous && len(before.Loose) == 0:
		if err = replace(link, change.Target); err != nil {
			return err
		}
	default:
		return errors.Join(ErrConflict, err)
	}
	return diskbarrier.Directory(filepath.Dir(link))
}

func publishRoles(i activation.Installation, before Layout) error {
	for n, role := range roles() {
		path := filepath.Join(i.Bin, role)
		target := filepath.Join(Link(i), role)
		if current, err := os.Readlink(path); err == nil {
			if current != target {
				return failedCheck(role, string(diagnostic.RoleLink), diagnostic.RoleLink.Wrap(ErrConflict))
			}
			continue
		}
		if before.Previous == "" {
			if err := os.Symlink(target, path); err != nil {
				return failedCheck(role, string(diagnostic.RolePublish), diagnostic.RolePublish.Wrap(err))
			}
			continue
		}
		id, err := identity(path)
		if err != nil || n >= len(before.Loose) || id != before.Loose[n] {
			return failedCheck(role, string(diagnostic.RoleChanged), diagnostic.RoleChanged.Wrap(errors.Join(ErrConflict, err)))
		}
		if err = replace(path, target); err != nil {
			return failedCheck(role, string(diagnostic.RolePublish), diagnostic.RolePublish.Wrap(err))
		}
	}
	return diskbarrier.Directory(i.Bin)
}

func replace(path, target string) error {
	return stageLink(filepath.Dir(path), target, filepath.Base(path))
}

// A probe creates and removes the same kind of link as a real switch.
// Only a switch supplies a destination for atomic publication.
func stageLink(parent, target, dest string) (result error) {
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	link, err := staged.Symlink(dir, target)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, link.Cleanup()) }()
	if dest == "" {
		return nil
	}
	return link.Rename(dest)
}
