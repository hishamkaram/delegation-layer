package activation

import (
	"context"
	"path/filepath"
	"slices"
)

// RegisterProfile associates an explicitly selected Gateway profile with its
// existing installation. The default is always inspected directly.
func RegisterProfile(ctx context.Context, root, profile string) error {
	if profile == "" || profile == filepath.Join(root, "gateway") {
		return nil
	}
	if !absolute(root) || !absolute(profile) {
		return ErrInvalid
	}
	state, err := Read()
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(state.Bindings, func(b Binding) bool { return b.Root == root })
	if idx < 0 || slices.Contains(state.Bindings[idx].Profiles, profile) {
		return nil
	}
	return WithLease(ctx, func(l *Lease) error {
		current := l.Snapshot()
		if current.ForRoot(root) != nil {
			return ErrConflict
		}
		for j, b := range current.Bindings {
			if b.Root != root {
				continue
			}
			if b.Installation != state.Bindings[idx].Installation {
				return ErrConflict
			}
			if slices.Contains(b.Profiles, profile) {
				return nil
			}
			current.Bindings[j].Profiles = append(b.Profiles, profile)
			return l.Save(current)
		}
		return ErrConflict
	})
}
