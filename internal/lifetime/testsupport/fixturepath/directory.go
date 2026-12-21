package fixturepath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Parent and directory handles pin invocation-created identity. A pathname
// alone, a failed Wait or an endpoint's absence never authorizes removal.
type Directory struct {
	path       string
	home       string
	name       string
	parent     *os.Root
	root       *os.Root
	parentInfo os.FileInfo
	info       os.FileInfo
}

// Temporary creates an invocation-owned directory under the native temp root.
// Call Finish even after a failed setup to close any acquired handles.
func Temporary(prefix string) (*Directory, error) {
	return TemporaryAt(os.TempDir(), prefix)
}

// TemporaryAt pins a new private directory and the caller-selected parent.
// The caller must Finish the result even on a partial acquisition.
func TemporaryAt(parent, prefix string) (*Directory, error) {
	base, err := filepath.Abs(parent)
	if err != nil {
		return &Directory{}, err
	}
	return create(base, prefix)
}

// TempDir keeps Go's test-selected temporary parent. An enclosing t.TempDir
// would recursively delete a replacement even after our own cleanup refused.
func TempDir(t *testing.T) string {
	t.Helper()
	parent := os.Getenv("GOTMPDIR")
	if parent == "" {
		parent = os.TempDir()
	}
	dir, permitRemoval := retainedAt(t, parent, "private-")
	permitRemoval()
	return dir.Path()
}

// Retained keeps a native temporary root until the test owner's cleanup
// permits removal. Call permitRemoval synchronously after all users join.
// On unresolved cleanup, close the handles and preserve the directory.
func Retained(t *testing.T, prefix string) (dir *Directory, permitRemoval func()) {
	t.Helper()
	return retainedAt(t, os.TempDir(), prefix)
}

func retainedAt(t *testing.T, parent, prefix string) (*Directory, func()) {
	t.Helper()
	dir, err := TemporaryAt(parent, prefix)
	remove := err != nil // No consumer received a partially acquired directory.
	t.Cleanup(func() {
		if !remove {
			t.Logf("retained fixture after unresolved closure: %s", dir.Path())
		}
		if finishErr := dir.Finish(remove); finishErr != nil {
			t.Error(finishErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir, func() { remove = true }
}

func create(base, prefix string) (*Directory, error) {
	owner, err := reserve(base, prefix)
	if err != nil {
		return owner, err
	}
	return owner, owner.pin()
}

// Record the empty directory before opening it. A restrictive umask can
// prevent opening or traversing it even though MkdirTemp succeeded.
func reserve(base, prefix string) (*Directory, error) {
	owner := &Directory{}
	var err error
	owner.home, err = filepath.EvalSymlinks(base)
	if err != nil {
		return owner, err
	}
	owner.parent, err = os.OpenRoot(owner.home)
	if err != nil {
		return owner, err
	}
	owner.parentInfo, err = owner.parent.Stat(".")
	if err != nil {
		return owner, err
	}
	owner.path, err = os.MkdirTemp(owner.home, prefix)
	if err != nil {
		return owner, err
	}
	owner.name = filepath.Base(owner.path)
	owner.info, err = owner.parent.Lstat(owner.name)
	if err != nil {
		return owner, err
	}
	return owner, owner.checkName()
}

func (d *Directory) pin() error {
	root, err := d.parent.OpenRoot(d.name)
	if err != nil {
		return err
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(opened, d.info) {
		err = fmt.Errorf("native fixture directory was replaced")
	}
	if err == nil && opened.Mode().Perm() != 0o700 {
		// Restore owner access through the pinned directory, never its name.
		err = root.Chmod(".", 0o700)
	}
	if err != nil {
		return errors.Join(err, root.Close())
	}
	d.root = root
	return d.Check()
}

func (d *Directory) Check() error {
	if d.root == nil {
		return fmt.Errorf("native directory identity is not pinned")
	}
	return d.checkName()
}

func (d *Directory) checkName() error {
	if d.parent == nil || d.info == nil || d.parentInfo == nil {
		return fmt.Errorf("native directory identity is not pinned")
	}
	parent, err := os.Lstat(d.home)
	if err != nil {
		return err
	}
	if !parent.IsDir() || !os.SameFile(parent, d.parentInfo) {
		return fmt.Errorf("native fixture parent was replaced")
	}
	named, err := d.parent.Lstat(d.name)
	if err != nil {
		return err
	}
	if !named.IsDir() || !os.SameFile(named, d.info) {
		return fmt.Errorf("native fixture directory was replaced")
	}
	return nil
}

func (d *Directory) Write(name string, data []byte) error {
	if err := d.Check(); err != nil {
		return err
	}
	file, err := d.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

func (d *Directory) Finish(remove bool) (resultErr error) {
	if remove && d.path != "" {
		if err := d.checkName(); err != nil {
			resultErr = err
		} else if d.root == nil {
			// Failed before opening. Only the matching, empty reservation
			// may be removed without a directory handle.
			resultErr = d.parent.Remove(d.name)
		} else {
			resultErr = d.parent.RemoveAll(d.name)
		}
	}
	if d.root != nil {
		resultErr = errors.Join(resultErr, d.root.Close())
	}
	if d.parent != nil {
		resultErr = errors.Join(resultErr, d.parent.Close())
	}
	return resultErr
}

// Path identifies the invocation for subprocess configuration. Filesystem
// operations below stay relative to the owned directory handle.
func (d *Directory) Path() string                          { return d.path }
func (d *Directory) Opened() bool                          { return d.root != nil }
func (d *Directory) Stat(name string) (os.FileInfo, error) { return d.root.Stat(name) }
func (d *Directory) Open(name string) (*os.File, error)    { return d.root.Open(name) }
func (d *Directory) OpenFile(name string, flags int, mode os.FileMode) (*os.File, error) {
	return d.root.OpenFile(name, flags, mode)
}
func (d *Directory) ReadFile(name string) ([]byte, error)      { return d.root.ReadFile(name) }
func (d *Directory) Mkdir(name string, mode os.FileMode) error { return d.root.Mkdir(name, mode) }
func (d *Directory) Rename(oldname, newname string) error      { return d.root.Rename(oldname, newname) }
func (d *Directory) Remove(name string) error                  { return d.root.Remove(name) }
