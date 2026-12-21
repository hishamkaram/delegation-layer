package expectation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/artifact"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/scenario"
)

func Save(cfg fixtureconfig.ProviderConfig, brief []byte, child bool) error {
	expectedStdout := filepath.Join(cfg.ArtifactDir, artifact.Name(child, "expected.stdout"))
	expectedStderr := filepath.Join(cfg.ArtifactDir, artifact.Name(child, "expected.stderr"))
	stdoutFile, err := os.OpenFile(expectedStdout, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("creating expected stdout: %w", err)
	}
	stderrFile, err := os.OpenFile(expectedStderr, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Join(err, stdoutFile.Close())
	}
	writeErr := scenario.Write(cfg, brief, stdoutFile, stderrFile, scenario.Expected)
	writeErr = errors.Join(writeErr, stdoutFile.Sync(), stderrFile.Sync(), stdoutFile.Close(), stderrFile.Close())
	return writeErr
}
