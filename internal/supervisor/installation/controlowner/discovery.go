package controlowner

import (
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// DiscoverControlOwnerExecutable selects the trusted default role. A selected
// explicit path remains nonempty on failure so the command owner can report it;
// optional default discovery declines only a missing installation or old copy.
func DiscoverControlOwnerExecutable(configuredRole string) string {
	if configuredRole != "" {
		if selected, err := installrunner.ResolveRunner(configuredRole, ""); err == nil {
			return selected
		}
		return configuredRole
	}
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	image, _ := debug.ReadBuildInfo()
	return discoverControlOwnerForImage(installlayout.CanonicalExecutablePath(self), image)
}

func discoverControlOwnerForImage(self string, image *debug.BuildInfo) string {
	if legacyref.IsLegacyStateRunnerPath(filepath.Dir(filepath.Dir(self)), self) {
		return ""
	}
	candidate := installlayout.ManagedRunnerFromExecutable(self)
	if installrunner.ManagedRunnerBuildInfo(image) {
		candidate = self
	}
	selected, err := installrunner.ResolveRunner(candidate, "")
	if err == nil {
		return selected
	}
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return ""
	}
	// A malformed or inaccessible selected role must not enable direct launch.
	// Control rechecks metadata before duplication and permit consumption.
	return candidate
}
