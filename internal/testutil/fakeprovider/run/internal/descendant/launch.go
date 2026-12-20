package descendant

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/orphan"

	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/artifact"
)

// Start runs the fixed child with inherited streams. The parent_exit scenario
// requires the parent to exit while the child still holds both streams.
func Start(cfg fixtureconfig.ProviderConfig, stdout, stderr io.Writer, publish func(int) error) (int, error) {
	out, ok := stdout.(*os.File)
	errout, valid := stderr.(*os.File)
	if !ok || !valid || out == nil || errout == nil {
		return 0, fmt.Errorf("parent_exit requires inherited output files: %w", os.ErrInvalid)
	}
	childCfg := cfg
	childCfg.Scenario = "child"
	childCfg.LifetimeMS = cfg.ChildLifetimeMS
	if childCfg.LifetimeMS == 0 {
		childCfg.LifetimeMS = cfg.LifetimeMS
	}
	childCfg.Answer = "child fixture answer"
	childPath := filepath.Join(cfg.ArtifactDir, "child.config.json")
	if err := artifact.WriteJSON(childPath, childCfg); err != nil {
		return 0, err
	}
	pid, launchErr := orphan.Provider(childPath, out, errout)
	if pid == 0 {
		return 0, launchErr
	}
	return pid, errors.Join(launchErr, publish(pid))
}
