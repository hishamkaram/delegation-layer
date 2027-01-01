// Package activation owns the per-user installation decision. Only the
// coordinator writes it. Hosts and supervisor owners take read-only snapshots.
package activation

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/installation/policy"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

type Phase string

const (
	Offered   Phase = "offered"
	Preparing Phase = "preparing"
	Restoring Phase = "restoring"
	Granted   Phase = "granted"
	Returning Phase = "returning"
	Resuming  Phase = "resuming"
)

type Installation struct {
	Bin     string `json:"bin"`
	Channel string `json:"channel"`
	// Source is the stable package entrypoint to check on a package change.
	Source string `json:"source,omitempty"`
	Node   string `json:"node,omitempty"`
}

type Binding struct {
	Root         string       `json:"root"`
	Profiles     []string     `json:"profiles,omitempty"`
	Installation Installation `json:"installation"`
}

type Change struct {
	Operation    string          `json:"operation"`
	Phase        Phase           `json:"phase"`
	Installation Installation    `json:"installation"`
	Roots        []string        `json:"roots"`
	Target       string          `json:"target"`
	Plan         json.RawMessage `json:"plan"`
}

type Default struct {
	Bin   string       `json:"bin"`
	Tasks policy.Tasks `json:"tasks"`
}

func (s State) Preference(bin string) policy.Tasks {
	for _, d := range s.Defaults {
		if d.Bin == bin {
			return d.Tasks
		}
	}
	return policy.Cancel
}

func (s *State) SetPreference(bin string, tasks policy.Tasks) {
	for index, d := range s.Defaults {
		if d.Bin == bin {
			s.Defaults[index].Tasks = tasks
			return
		}
	}
	s.Defaults = append(s.Defaults, Default{Bin: bin, Tasks: tasks})
}

type State struct {
	Defaults []Default `json:"defaults,omitempty"`
	Schema   int       `json:"schema"`
	Bindings []Binding `json:"bindings,omitempty"`
	Change   *Change   `json:"change,omitempty"`
}

var (
	ErrInvalid  = errors.New("installation upgrade record is invalid")
	ErrConflict = errors.New("another upgrade owns this installation")
)

func absolute(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != string(filepath.Separator)
}

func (i Installation) valid() bool {
	if !absolute(i.Bin) || (i.Source != "" && !absolute(i.Source)) {
		return false
	}
	if i.Node != "" && (!absolute(i.Node) || i.Channel != "npm") {
		return false
	}
	return i.Channel == "npm" || i.Channel == "homebrew" || i.Channel == "shell"
}

func (s State) validate() error {
	if s.Schema != 1 {
		return ErrInvalid
	}
	bins := make(map[string]bool)
	for _, d := range s.Defaults {
		if !absolute(d.Bin) || !d.Tasks.Valid() || bins[d.Bin] {
			return ErrInvalid
		}
		bins[d.Bin] = true
	}
	seen := make(map[string]Installation)
	for _, b := range s.Bindings {
		if !absolute(b.Root) || !b.Installation.valid() || seen[b.Root].Bin != "" {
			return ErrInvalid
		}
		for index, p := range b.Profiles {
			if !absolute(p) || slices.Contains(b.Profiles[:index], p) {
				return ErrInvalid
			}
		}
		seen[b.Root] = b.Installation
	}
	return s.Change.validate(seen)
}

func (c *Change) validate(seen map[string]Installation) error {
	if c == nil {
		return nil
	}
	if _, err := infraupgrade.ParseUpgradeOperationID(c.Operation); err != nil || !c.Installation.valid() || !absolute(c.Target) || len(c.Roots) == 0 || len(c.Plan) == 0 || c.Plan[0] != '{' {
		return ErrInvalid
	}
	for index, r := range c.Roots {
		if !absolute(r) || slices.Contains(c.Roots[:index], r) || (seen[r].Bin != "" && seen[r].Bin != c.Installation.Bin) {
			return ErrInvalid
		}
	}
	switch c.Phase {
	case Offered, Preparing, Restoring, Granted, Returning, Resuming:
		return nil
	default:
		return ErrInvalid
	}
}

// ForRoot scopes both coordination and host quiescence to participating roots.
func (s State) ForRoot(root string) *Change {
	if s.Change != nil {
		for _, r := range s.Change.Roots {
			if r == root {
				return s.Change
			}
		}
	}
	return nil
}

func (s State) Binding(root string) (Installation, bool) {
	for _, b := range s.Bindings {
		if b.Root == root {
			return b.Installation, true
		}
	}
	return Installation{}, false
}

// Restarting permits hosts to re-enter the selected installation after a
// switch or return to the previous one after a failed preparation.
func (c *Change) Restarting() bool {
	return c != nil && (c.Phase == Resuming || c.Phase == Returning)
}

func (c *Change) Paused() bool {
	return c.Started() && !c.Restarting()
}

// Started separates a change that is being made from one that is only offered.
func (c *Change) Started() bool { return c != nil && c.Phase != Offered }

// Authorize is checked inside the bootstrap lease. A late begin cannot create
// a second drain after the installation owner has decided to return or switch.
func (c *Change) Authorize(request infraupgrade.UpgradeRequest) error {
	if !c.Paused() {
		if request.Action == infraupgrade.UpgradeBegin || request.Action == infraupgrade.UpgradeCheck {
			return ErrConflict
		}
		return nil
	}
	if c.Operation != string(request.OperationID) {
		return ErrConflict
	}
	switch request.Action {
	case infraupgrade.UpgradeStatus, infraupgrade.UpgradeCapabilities, infraupgrade.UpgradeEnsure, infraupgrade.UpgradePrepare:
		return ErrConflict
	case infraupgrade.UpgradeBegin, infraupgrade.UpgradeCheck:
		if c.Phase == Preparing {
			return nil
		}
	case infraupgrade.UpgradeAbandon:
		if c.Phase == Restoring {
			return nil
		}
	case infraupgrade.UpgradeComplete, infraupgrade.UpgradeReadyCurrent:
		if c.Phase == Granted {
			return nil
		}
	}
	return ErrConflict
}
