package run

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/descendant"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/expectation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/scenario"
)

// ExitError carries a deliberate finite fixture exit status to cmd/provider.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("fixture provider exit %d", e.Code) }

// RunProvider executes one finite configured fixture using the supplied streams.
// It is the unit-test convenience form and uses the declared config literals.
func RunProvider(configPath string, input io.Reader, stdout, stderr io.Writer) error {
	return runProvider(configPath, nil, input, stdout, stderr, false)
}

// RunProviderArgs runs the provider after verifying explicit inert literals
// against fixtureconfig.ProviderConfig.Argv. The literals are recorded but never executed.
func RunProviderArgs(configPath string, literalArgs []string, input io.Reader, stdout, stderr io.Writer) error {
	return runProvider(configPath, literalArgs, input, stdout, stderr, false)
}

// RunChild is used only by the provider's fixed self-helper invocation.
func RunChild(configPath string, _ io.Reader, stdout, stderr io.Writer) error {
	return runProvider(configPath, nil, strings.NewReader(""), stdout, stderr, true)
}

func runProvider(configPath string, literalArgs []string, input io.Reader, stdout, stderr io.Writer, child bool) error {
	if input == nil || stdout == nil || stderr == nil {
		return errors.New("provider streams must be nonnil")
	}
	cfg, err := fixtureconfig.Load(configPath, child)
	if err != nil {
		return err
	}
	if child {
		cfg.Scenario = "child"
	}
	if literalArgs == nil {
		literalArgs = append([]string(nil), cfg.Argv...)
	}
	brief, entry, err := invocation.Begin(cfg, literalArgs, input, child)
	if err != nil {
		return err
	}
	if !slices.Equal(literalArgs, cfg.Argv) {
		return fmt.Errorf("provider literal argv does not match config")
	}
	if err = expectation.Save(cfg, brief, child); err != nil {
		return err
	}
	childPID, err := runProviderScenario(cfg, brief, stdout, stderr, child, entry)
	if err != nil {
		return err
	}
	exitCode := 0
	if cfg.Scenario == "nonzero" {
		exitCode = 7
	}
	if err = entry.Complete(child, exitCode, childPID); err != nil {
		return err
	}
	if exitCode != 0 {
		return &ExitError{Code: exitCode}
	}
	return nil
}

func runProviderScenario(cfg fixtureconfig.ProviderConfig, brief []byte, stdout, stderr io.Writer, child bool, entry invocation.Receipt) (int, error) {
	childPID := 0
	var err error
	if cfg.Scenario == "parent_exit" && !child {
		childPID, err = descendant.Start(cfg, stdout, stderr, entry.PublishChild)
		if err != nil {
			return 0, err
		}
	} else if err = scenario.Write(cfg, brief, stdout, stderr, scenario.Live); err != nil {
		return 0, err
	}
	return childPID, nil
}
