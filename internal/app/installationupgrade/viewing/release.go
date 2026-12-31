// Package viewing decides which installed release shows one task to a person,
// and whether that process may also start a new task. Showing a task never
// registers a state root, applies an update or stops anything.
package viewing

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
	"golang.org/x/mod/semver"
)

var (
	ErrPaused     = errors.New("an update of this installation is not finished")
	ErrUnselected = errors.New("this process is not the installation that runs tasks in this state root")
)

// Release returns the executable of the selected release if it should take over
// from this process, or "" if this process shows the task itself. An older
// release does not take over, because it may lack the view.
func Release(current entry.Selection, state activation.State, root, version string) (string, error) {
	if current.Installation.Bin == "" || state.ForRoot(root).Paused() {
		return "", nil
	}
	selected, err := executable(current.Installation)
	if err != nil || selected == "" || selected == current.Self {
		return "", err
	}
	// A managed release is in a directory that starts with its version.
	name, _, _ := strings.Cut(filepath.Base(filepath.Dir(selected)), "-")
	if semver.Compare("v"+name, "v"+version) < 0 {
		return "", nil
	}
	return selected, nil
}

// MayStart says why this process must not start a task in the root. A build
// that no installation manages may, as it may with every other command.
func MayStart(current entry.Selection, state activation.State, root string) error {
	if current.Installation.Bin == "" {
		return nil
	}
	if state.ForRoot(root).Paused() {
		return ErrPaused
	}
	bound, found := state.Binding(root)
	if !found || bound != current.Installation {
		return ErrUnselected
	}
	selected, err := executable(bound)
	if err != nil {
		return err
	}
	if selected != current.Self {
		return ErrUnselected
	}
	return nil
}

// executable returns the selected release, or "" if none is installed yet.
func executable(i activation.Installation) (string, error) {
	selected, err := verifiedexec.LocatePath(filepath.Join(i.Bin, "delegate"))
	if pathstate.OnlyMissing(err) {
		return "", nil
	}
	return selected, err
}
