// Package staging owns one temporary release download. Only the archive
// and empty directory created by this invocation may be removed.
package staging

import (
	"crypto/rand"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
)

type archive struct {
	parent  *os.Root
	dir     *os.Root
	name    string
	entry   string
	created os.FileInfo
	file    *staged.Entry
}

// Create returns a writer and cleanup even on partial setup. The caller
// closes the writer before use. A second handle pins the inode until cleanup.
func Create(name string) (*os.File, func() error, error) {
	a := &archive{name: name, entry: "delegate-download-" + rand.Text()}
	f, err := a.open()
	return f, a.cleanup, err
}

func (a *archive) open() (*os.File, error) {
	var err error
	a.parent, err = os.OpenRoot(os.TempDir())
	if err != nil {
		return nil, err
	}
	if err = a.parent.Mkdir(a.entry, 0o700); err != nil {
		return nil, err
	}
	a.created, err = a.parent.Lstat(a.entry)
	if err != nil {
		return nil, err
	}
	a.dir, err = a.parent.OpenRoot(a.entry)
	if err != nil {
		return nil, err
	}
	if err = a.checkDirectory(); err != nil {
		return nil, err
	}
	var writer *os.File
	writer, a.file, err = staged.Create(a.dir, a.name)
	return writer, err
}

func (a *archive) checkDirectory() error {
	parent, err := a.parent.Stat(".")
	if err != nil {
		return err
	}
	path, err := os.Stat(a.parent.Name())
	if err != nil {
		return err
	}
	entry, err := a.parent.Lstat(a.entry)
	if err != nil {
		return err
	}
	if !os.SameFile(parent, path) || !entry.IsDir() || !os.SameFile(a.created, entry) {
		return os.ErrInvalid
	}
	if a.dir != nil {
		dir, err := a.dir.Stat(".")
		if err != nil || !os.SameFile(dir, entry) {
			return errors.Join(os.ErrInvalid, err)
		}
	}
	return nil
}

func (a *archive) remove() error {
	if a.created == nil {
		return nil
	}
	if err := a.checkDirectory(); err != nil {
		return err
	}
	if a.file != nil {
		err := a.file.Cleanup()
		a.file = nil
		if err != nil {
			return err
		}
		if err = a.checkDirectory(); err != nil {
			return err
		}
	}
	return a.parent.Remove(a.entry)
}

func (a *archive) cleanup() error {
	err := a.remove()
	if a.file != nil {
		err = errors.Join(err, a.file.Close())
	}
	if a.dir != nil {
		err = errors.Join(err, a.dir.Close())
	}
	if a.parent != nil {
		err = errors.Join(err, a.parent.Close())
	}
	return err
}
