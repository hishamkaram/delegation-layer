// Package entry resolves upgrade entrypoints without starting a supervisor.
package entry

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification/probe"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type Selection struct {
	Installation activation.Installation
	Self         string
	Formula      bool
}

func Current(state activation.State) (Selection, error) {
	self, err := os.Executable()
	if err != nil {
		return Selection{}, err
	}
	self, err = verifiedexec.LocatePath(self)
	if err != nil {
		return Selection{}, err
	}
	for _, b := range state.Bindings {
		selected, resolveErr := verifiedexec.LocatePath(filepath.Join(b.Installation.Bin, "delegate"))
		if resolveErr == nil && selected == self {
			return Selection{Self: self, Installation: b.Installation}, nil
		}
	}
	libexec := filepath.Join(filepath.Dir(filepath.Dir(self)), "libexec")
	if _, err = os.Lstat(filepath.Join(libexec, "delegate-release.json")); errors.Is(err, os.ErrNotExist) {
		return Selection{Self: self}, nil
	}
	source, err := probe.HomebrewSource(libexec)
	if err != nil {
		return Selection{}, diagnostic.Formula.Wrap(err)
	}
	installed, err := verifiedexec.LocatePath(source)
	if err != nil || installed != self {
		return Selection{}, diagnostic.Formula.Wrap(errors.Join(activation.ErrConflict, err))
	}
	base, err := activation.Directory()
	if err != nil {
		return Selection{}, err
	}
	return Selection{Self: self, Formula: true, Installation: activation.Installation{Channel: "homebrew", Source: source, Bin: filepath.Join(base, "homebrew", "bin")}}, nil
}

func (s Selection) PreferenceBin() string {
	if s.Installation.Bin != "" {
		return s.Installation.Bin
	}
	return filepath.Dir(s.Self)
}

func (s Selection) FormulaArchive() (release.Archive, error) {
	if s.Installation.Channel != "homebrew" {
		return release.Archive{}, activation.ErrInvalid
	}
	return release.Homebrew(filepath.Join(filepath.Dir(filepath.Dir(s.Installation.Source)), "libexec"))
}

func (s Selection) Register(ctx context.Context, state activation.State, root string) error {
	if s.Installation.Bin == "" {
		return nil
	}
	if b, ok := state.Binding(root); ok {
		if b != s.Installation {
			return diagnostic.Binding.Wrap(activation.ErrConflict)
		}
		return nil
	}
	return activation.WithLease(ctx, func(l *activation.Lease) error {
		current := l.Snapshot()
		if current.Change != nil && current.Change.Installation == s.Installation {
			return diagnostic.Pending.Wrap(activation.ErrConflict)
		}
		if b, ok := current.Binding(root); ok {
			if b != s.Installation {
				return diagnostic.Binding.Wrap(activation.ErrConflict)
			}
			return nil
		}
		current.Bindings = append(current.Bindings, activation.Binding{Root: root, Installation: s.Installation})
		return l.Save(current)
	})
}
