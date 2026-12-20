package reclaim

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/internal/ownedpath"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/privatedir"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
)

// Remove deletes only a validated owned family and an empty organized task
// parent. Root-ID and top-level parents remain shared with other admissions.
func Remove(layout taskremote.RemoteDataLayout, root, rootID, id string, family remotedata.Family) error {
	path, err := remotedata.Path(layout, root, rootID, id, family)
	if err != nil {
		return err
	}
	parent, err := ownedpath.Open(filepath.Dir(root), filepath.Dir(path), false)
	if task.RecordAbsent(err) {
		return syncOwnedAbsence(filepath.Dir(root), filepath.Dir(path), syncRoot)
	}
	if err != nil {
		return err
	}
	err = errors.Join(removeFamily(parent, filepath.Base(path), syncRoot), parent.Close())
	if err != nil || layout != taskremote.RemoteDataOrganized {
		return err
	}
	return pruneTaskParent(filepath.Dir(root), filepath.Dir(filepath.Dir(path)), id)
}

func removeFamily(parent *os.Root, name string, syncDirectory func(*os.Root) error) error {
	info, err := parent.Lstat(name)
	if task.RecordAbsent(err) {
		return syncDirectory(parent)
	}
	if err != nil {
		return err
	}
	if err = privatedir.Validate(info); err != nil {
		return err
	}
	if err = parent.RemoveAll(name); err != nil {
		return err
	}
	return syncDirectory(parent)
}

func pruneTaskParent(base, parentPath, id string) error {
	parent, err := ownedpath.Open(base, parentPath, false)
	if task.RecordAbsent(err) {
		return syncOwnedAbsence(base, parentPath, syncRoot)
	}
	if err != nil {
		return err
	}
	return errors.Join(removeEmpty(parent, id), syncRoot(parent), parent.Close())
}

// A prior removal may be visible after its barrier failed. A retry acknowledges
// absence only after syncing its nearest existing, validated parent.
func syncOwnedAbsence(base, path string, syncDirectory func(*os.Root) error) (resultErr error) {
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return errors.Join(err, errors.New("remote data parent escapes its root"))
	}
	current, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, current.Close()) }()
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		next, openErr := privatedir.Open(current, name, false)
		if task.RecordAbsent(openErr) {
			return syncDirectory(current)
		}
		if openErr != nil {
			return openErr
		}
		if closeErr := current.Close(); closeErr != nil {
			return errors.Join(closeErr, next.Close())
		}
		current = next
	}
	return syncDirectory(current)
}

func syncRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
