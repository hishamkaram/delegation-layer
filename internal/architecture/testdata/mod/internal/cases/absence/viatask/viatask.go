// Package viatask decides absence while importing only task
// among the durability stores.
package viatask

import (
	"errors"
	"io/fs"
	"os"

	tdtask "example.test/fixture/internal/task"
)

// Store keeps the import in use.
var Store = tdtask.ErrEvidenceFault

// recordAbsent decides absence of an error that may come from a record
// store outside task.RecordAbsent.
func recordAbsent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) // want "classify/decide errors.Is decides fs.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// fileAbsent decides absence of its own plain filesystem error.
func fileAbsent(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// Decide keeps both decisions referenced.
func Decide(err error, path string) (bool, bool) {
	return recordAbsent(err), fileAbsent(path)
}

// fsOpenAbsent decides absence of a registered plain fs.FS open.
func fsOpenAbsent(fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err == nil {
		_ = f.Close()
	}
	return errors.Is(err, fs.ErrNotExist)
}

// fsStatAbsent decides absence of a registered plain fs.Stat.
func fsStatAbsent(fsys fs.FS, name string) bool {
	_, err := fs.Stat(fsys, name)
	return errors.Is(err, fs.ErrNotExist)
}

// fsReadAbsent decides absence of an fs source that is not registered.
func fsReadAbsent(fsys fs.FS, name string) bool {
	_, err := fs.ReadFile(fsys, name)
	return errors.Is(err, fs.ErrNotExist) // want "classify/decide errors.Is decides fs.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// DecideFS keeps the fs decisions referenced.
func DecideFS(fsys fs.FS, name string) (bool, bool, bool) {
	return fsOpenAbsent(fsys, name), fsStatAbsent(fsys, name), fsReadAbsent(fsys, name)
}
