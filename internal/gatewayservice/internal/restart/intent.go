// Package restart records an interrupted service replacement. Every access
// is serialized by the Gateway profile owner. No record supplies a command.
package restart

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
)

type Intent struct {
	Unit     string `json:"unit"`
	Previous string `json:"previous"`
	Target   string `json:"target"`
	PATH     string `json:"path"`
}

func path(profile string) string {
	return filepath.Join(profile, ".delegate-service-restart.json")
}

func read(profile string) (Intent, bool, error) {
	saved, err := guijournal.ReadJSON[Intent](path(profile))
	if pathstate.OnlyMissing(err) {
		return Intent{}, false, nil
	}
	return saved, err == nil, err
}

func (i Intent) Pending(profile string) (bool, error) {
	saved, found, err := read(profile)
	if err != nil || !found {
		return false, err
	}
	if saved != i {
		return false, servicefault.ErrServiceChanged
	}
	// Resolve an interrupted publication before stopping any manager.
	return true, guijournal.Barrier(profile)
}

func (i Intent) Begin(profile string) error {
	return guijournal.WriteJSON(path(profile), i)
}

func (i Intent) Finish(profile string) error {
	pending, err := i.Pending(profile)
	if err != nil || !pending {
		return err
	}
	return remove(profile)
}

// Cancel is reserved for an explicit service stop or uninstall. Either
// generation may be selected when an interrupted replacement is stopped.
func Cancel(profile, unit, executable string) error {
	saved, found, err := read(profile)
	if err != nil || !found {
		return err
	}
	if saved.Unit != unit || (saved.Previous != executable && saved.Target != executable) {
		return servicefault.ErrServiceChanged
	}
	return remove(profile)
}

func remove(profile string) error {
	if err := os.Remove(path(profile)); err != nil {
		return err
	}
	return guijournal.Barrier(profile)
}
