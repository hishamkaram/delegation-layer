//go:build linux || darwin

package fixturepath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func New() (*Directory, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return &Directory{}, err
	}
	owner, err := create(home, ".delegate-native-scheduler-signals-")
	if err != nil {
		return owner, err
	}
	return owner, nativeSchedulerOutsideWorkspace(owner.path)
}

func nativeSchedulerOutsideWorkspace(path string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	// Go tests run in their package directory. Check the complete enclosing
	// module, rather than just this package's working directory.
	for directory := cwd; ; directory = filepath.Dir(directory) {
		if _, statErr := os.Stat(filepath.Join(directory, "go.mod")); statErr == nil {
			relative, relErr := filepath.Rel(directory, path)
			if relErr != nil || filepath.IsLocal(relative) {
				return fmt.Errorf("native acceptance base must be outside the workspace")
			}
			return nil
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		if filepath.Dir(directory) == directory {
			return fmt.Errorf("cannot verify native acceptance workspace boundary")
		}
	}
}

func Supervisor(root *Directory) (directory *Directory, resultErr error) {
	directory = &Directory{home: root.path, path: filepath.Join(root.path, ".supervisor"), name: ".supervisor", parentInfo: root.info}
	var err error
	directory.parent, err = os.OpenRoot(root.path)
	if err != nil {
		return directory, err
	}
	directory.root, err = directory.parent.OpenRoot(".supervisor")
	if err != nil {
		return directory, err
	}
	directory.info, err = directory.root.Stat(".")
	if err != nil {
		return directory, err
	}
	return directory, directory.Check()
}
