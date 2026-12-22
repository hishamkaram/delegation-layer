// Package staged owns temporary entries used to publish installation changes.
// The caller retains the parent root until Cleanup returns.
package staged

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

type Entry struct {
	dir      *os.Root
	name     string
	original os.FileInfo
	pin      *os.File
	target   string
	released bool
}

// Create returns a writer that must close before publication. Keep a read
// handle to the same inode until cleanup, including across writer close.
func Create(dir *os.Root, name string) (*os.File, *Entry, error) {
	writer, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, err
	}
	info, err := writer.Stat()
	if err != nil {
		return nil, nil, errors.Join(err, writer.Close())
	}
	e := &Entry{dir: dir, name: name, original: info}
	e.pin, err = dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err == nil {
		var held os.FileInfo
		held, err = e.pin.Stat()
		if err == nil && !os.SameFile(info, held) {
			err = os.ErrInvalid
		}
	}
	if err != nil {
		return nil, nil, errors.Join(err, e.Cleanup(), writer.Close())
	}
	return writer, e, nil
}

// Symlink stages the link itself in the destination directory. No temporary
// directory or traversal through the link is needed.
func Symlink(dir *os.Root, target string) (*Entry, error) {
	name := ".delegate-link-" + rand.Text()
	if err := dir.Symlink(target, name); err != nil {
		return nil, err
	}
	info, err := dir.Lstat(name)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return nil, errors.Join(os.ErrInvalid, err)
	}
	return &Entry{dir: dir, name: name, original: info, target: target}, nil
}

func (e *Entry) check() error {
	if e.released {
		return os.ErrInvalid
	}
	parent, err := e.dir.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(e.dir.Name())
	if err != nil || !os.SameFile(parent, current) {
		return errors.Join(os.ErrInvalid, err)
	}
	item, err := e.dir.Lstat(e.name)
	if err != nil || !os.SameFile(item, e.original) {
		return errors.Join(os.ErrInvalid, err)
	}
	if e.target != "" {
		target, readErr := e.dir.Readlink(e.name)
		if readErr != nil || target != e.target {
			return errors.Join(os.ErrInvalid, readErr)
		}
	}
	return nil
}

func (e *Entry) Path() (string, error) {
	if err := e.check(); err != nil {
		return "", err
	}
	// The consumer may run in a different directory. Preserve literal ".."
	// until symlinks in both the working directory and the parent resolve.
	dir := e.dir.Name()
	if !filepath.IsAbs(dir) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = wd + string(os.PathSeparator) + dir
	}
	// Resolve only the parent. The final entry may itself be a symlink.
	parent, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(parent, e.name)
	item, err := os.Lstat(path)
	if err != nil || !os.SameFile(item, e.original) {
		return "", errors.Join(os.ErrInvalid, err)
	}
	return path, nil
}

func (e *Entry) Link(dest string) error {
	if err := e.check(); err != nil {
		return err
	}
	return e.dir.Link(e.name, dest)
}

func (e *Entry) Rename(dest string) error {
	if err := e.check(); err != nil {
		return err
	}
	if err := e.dir.Rename(e.name, dest); err != nil {
		return err
	}
	// A later barrier failure cannot return ownership of the old name.
	e.released = true
	return nil
}

// Close releases the handle without deleting anything when the enclosing
// operation has lost its own directory authority.
func (e *Entry) Close() error {
	e.released = true
	if e.pin == nil {
		return nil
	}
	pin := e.pin
	e.pin = nil
	return pin.Close()
}

func (e *Entry) Cleanup() error {
	if e.released {
		return e.Close()
	}
	err := e.check()
	if err == nil {
		err = e.dir.Remove(e.name)
	}
	return errors.Join(err, e.Close())
}
