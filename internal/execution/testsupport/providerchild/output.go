package providerchild

import (
	"errors"
	"io"
	"os"
	"strings"

	childenv "github.com/hishamkaram/delegation-layer/internal/execution/testsupport/providerchild/environment"
	childwire "github.com/hishamkaram/delegation-layer/internal/execution/testsupport/providerchild/wire"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// The test executable is a finite real child. Self-exit prevents the Go test
// harness's PASS banner from becoming fake provider stdout.
func Run() {
	mode := childenv.RequestedMode()
	if mode == "" {
		return
	}
	if err := helperOutput(mode); err != nil {
		os.Exit(31)
	}
	if mode == "nonzero" {
		os.Exit(7)
	}
	os.Exit(0)
}

func helperOutput(mode string) error {
	if mode == childenv.Mode {
		return childenv.Write(os.Stdout)
	}
	if script, ok := childwire.Script(mode); ok {
		return childwire.Run(script)
	}
	brief, err := io.ReadAll(io.LimitReader(os.Stdin, task.MaxBriefSize+1))
	if err != nil {
		return err
	}
	if len(brief) > task.MaxBriefSize {
		return errors.New("brief overflow")
	}
	if mode == "large" {
		if _, err = io.Copy(os.Stdout, strings.NewReader(strings.Repeat("Ωx", 400000))); err != nil {
			return err
		}
		_, err = io.Copy(os.Stderr, strings.NewReader(strings.Repeat("late-error-stream\n", 80000)))
		return err
	}
	_, err = os.Stdout.Write(brief)
	return err
}
