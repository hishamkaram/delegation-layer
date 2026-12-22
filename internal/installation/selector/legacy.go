package selector

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
)

// Legacy selects the prior package only from an exact private binding.
// Old global npm installed the shell roles. The old formula split them
// between bin and libexec. Never search siblings, PATH or other kegs.
func Legacy(i activation.Installation, client, daemon string) (Layout, error) {
	if !filepath.IsAbs(client) || filepath.Base(client) != "pueue" || filepath.Clean(client) != client {
		return Layout{}, ErrConflict
	}
	sup := filepath.Dir(client)
	if daemon != filepath.Join(sup, "pueued") {
		return Layout{}, ErrConflict
	}
	bin, err := legacyBin(i, sup)
	if err != nil {
		return Layout{}, err
	}
	layout := Layout{Previous: bin, External: true}
	if bin != sup {
		layout.Supervisor = sup
	}
	if err = layout.verify(); err != nil {
		return Layout{}, err
	}
	for _, role := range roles() {
		id, err := identity(layout.rolePath(role))
		if err != nil {
			return Layout{}, failedCheck(role, RoleInvalid, err)
		}
		layout.Loose = append(layout.Loose, id)
	}
	return layout, nil
}

func legacyBin(i activation.Installation, sup string) (string, error) {
	switch i.Channel {
	case "npm":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir, err := filepath.EvalSymlinks(filepath.Join(home, ".local", "bin"))
		if err != nil || dir != sup {
			return "", errors.Join(ErrConflict, err)
		}
		return dir, nil
	case "homebrew":
		prefix, ok := strings.CutSuffix(i.Source, filepath.Join("opt", "delegation-layer", "bin", "delegate"))
		if !ok || !filepath.IsAbs(prefix) || !strings.HasSuffix(prefix, string(filepath.Separator)) {
			return "", ErrConflict
		}
		keg := filepath.Dir(sup)
		if filepath.Base(sup) != "libexec" || filepath.Dir(keg) != filepath.Join(prefix, "Cellar", "delegation-layer") {
			return "", ErrConflict
		}
		return filepath.Join(keg, "bin"), nil
	default:
		return "", ErrConflict
	}
}

func (l Layout) SupervisorDir() string {
	if l.Supervisor != "" {
		return l.Supervisor
	}
	return l.Previous
}

func (l Layout) rolePath(role string) string {
	dir := l.Previous
	if role == "pueue" || role == "pueued" {
		dir = l.SupervisorDir()
	}
	return filepath.Join(dir, role)
}
