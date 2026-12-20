package launchgate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianlaunchproject "github.com/hishamkaram/delegation-layer/internal/guardian/launchproject"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	LaunchGateMode       = "--lifetime-launch-gate"
	lifetimeLaunchGateFD = "--gate-fd"
	lifetimeLaunchToken  = byte(1)
)

type LaunchGate interface {
	Started(error) error
	Release() error
	Abort() error
}

type LaunchGateFactory func(*exec.Cmd, *guardianlaunchproject.ProjectDirectory) (LaunchGate, error)

type runnerLifetimeLaunchGate struct {
	reader *os.File
	writer *os.File
}

// NewLaunchGateFactory wraps a provider in the current managed
// runner. The wrapper blocks inside the configured process scope until the
// guardian has durably recorded that exact PID, then execs the provider in the
// same process. Execution remains the sole owner of cmd.Wait.
func NewLaunchGateFactory(runner string) LaunchGateFactory {
	return func(cmd *exec.Cmd, project *guardianlaunchproject.ProjectDirectory) (LaunchGate, error) {
		if cmd == nil || cmd.Process != nil || cmd.ProcessState != nil {
			return nil, task.ErrEvidenceFault
		}
		if !filepath.IsAbs(runner) || filepath.Clean(runner) != runner {
			return nil, task.ErrEvidenceFault
		}
		providerPath := cmd.Path
		if !filepath.IsAbs(providerPath) || filepath.Clean(providerPath) != providerPath {
			return nil, task.ErrEvidenceFault
		}
		providerArgs := slices.Clone(cmd.Args)
		if len(providerArgs) == 0 {
			providerArgs = []string{providerPath}
		}
		if providerArgs[0] == "" {
			return nil, task.ErrEvidenceFault
		}
		projectArgs, err := project.Arguments(3 + len(cmd.ExtraFiles))
		if err != nil {
			return nil, err
		}

		reader, writer, err := os.Pipe()
		if err != nil {
			return nil, fmt.Errorf("create lifetime launch gate: %w", err)
		}
		gate := &runnerLifetimeLaunchGate{reader: reader, writer: writer}
		if project.InheritsDescriptor() {
			cmd.ExtraFiles = append(cmd.ExtraFiles, project.File)
		}
		gateFD := 3 + len(cmd.ExtraFiles)
		cmd.ExtraFiles = append(cmd.ExtraFiles, reader)
		cmd.Path = runner
		cmd.Args = []string{
			runner,
			LaunchGateMode,
			lifetimeLaunchGateFD,
			strconv.Itoa(gateFD),
		}
		cmd.Args = append(cmd.Args, projectArgs...)
		cmd.Args = append(cmd.Args, "--", providerPath)
		cmd.Args = append(cmd.Args, providerArgs...)
		return gate, nil
	}
}

func (g *runnerLifetimeLaunchGate) Started(startErr error) error {
	if g == nil {
		return task.ErrEvidenceFault
	}
	closeErr := closeLifetimeLaunchGateFile(&g.reader)
	if startErr != nil {
		closeErr = errors.Join(closeErr, closeLifetimeLaunchGateFile(&g.writer))
	}
	return closeErr
}

func (g *runnerLifetimeLaunchGate) Release() error {
	if g == nil || g.writer == nil {
		return task.ErrEvidenceFault
	}
	_, writeErr := g.writer.Write([]byte{lifetimeLaunchToken})
	closeErr := closeLifetimeLaunchGateFile(&g.writer)
	return errors.Join(writeErr, closeErr)
}

func (g *runnerLifetimeLaunchGate) Abort() error {
	if g == nil {
		return nil
	}
	return errors.Join(closeLifetimeLaunchGateFile(&g.reader), closeLifetimeLaunchGateFile(&g.writer))
}

func closeLifetimeLaunchGateFile(file **os.File) error {
	if file == nil || *file == nil {
		return nil
	}
	current := *file
	*file = nil
	return current.Close()
}

func RunLaunchGate(args []string, execProcess func(string, []string, []string) error) error {
	parsed, err := parseLifetimeLaunchGateArguments(args)
	if err != nil || execProcess == nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	gate := os.NewFile(uintptr(parsed.gateFD), "delegate-provider-launch-gate")
	if gate == nil {
		return task.ErrEvidenceFault
	}
	var token [1]byte
	_, readErr := io.ReadFull(gate, token[:])
	closeErr := gate.Close()
	if readErr != nil || closeErr != nil || token[0] != lifetimeLaunchToken {
		return prooferr.Classify(task.ErrEvidenceFault, readErr, closeErr)
	}
	if parsed.projectFD != 0 {
		if err = guardianlaunchproject.EnterInherited(parsed.projectFD, parsed.project); err != nil {
			return err
		}
	}
	if parsed.pathContext != nil {
		if err = guardianlaunchproject.EnterPath(*parsed.pathContext); err != nil {
			return err
		}
	}
	return execProcess(parsed.providerPath, parsed.providerArgs, os.Environ())
}

type lifetimeLaunchArguments struct {
	gateFD       int
	projectFD    int
	project      taskdirectory.DirectoryIdentity
	pathContext  *taskconnector.ConnectorContext
	providerPath string
	providerArgs []string
}

func parseLifetimeLaunchGateArguments(args []string) (parsed lifetimeLaunchArguments, err error) {
	if len(args) < 5 || args[0] != lifetimeLaunchGateFD {
		return parsed, task.ErrEvidenceFault
	}
	parsed.gateFD, err = strconv.Atoi(args[1])
	if err != nil || parsed.gateFD < 3 {
		return parsed, task.ErrEvidenceFault
	}
	remaining := args[2:]
	switch remaining[0] {
	case guardianlaunchproject.FDOption:
		remaining, err = parsed.readProjectArguments(remaining)
	case guardianlaunchproject.PathOption:
		remaining, err = parsed.readPathProjectArguments(remaining)
	}
	if err != nil {
		return parsed, err
	}
	if len(remaining) < 3 || remaining[0] != "--" {
		return parsed, task.ErrEvidenceFault
	}
	parsed.providerPath, parsed.providerArgs = remaining[1], slices.Clone(remaining[2:])
	if !filepath.IsAbs(parsed.providerPath) || filepath.Clean(parsed.providerPath) != parsed.providerPath || len(parsed.providerArgs) == 0 || parsed.providerArgs[0] == "" {
		return parsed, task.ErrEvidenceFault
	}
	return parsed, nil
}

func (p *lifetimeLaunchArguments) readPathProjectArguments(args []string) ([]string, error) {
	if len(args) < 5 || len(args[1]) > controlrecord.MaxControlRecordSize {
		return nil, task.ErrEvidenceFault
	}
	var binding taskconnector.ConnectorContext
	if err := controlrecord.DecodeStrict([]byte(args[1]), &binding); err != nil {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if err := guardianlaunchproject.ValidatePath(binding); err != nil {
		return nil, err
	}
	p.pathContext = &binding
	return args[2:], nil
}

func (p *lifetimeLaunchArguments) readProjectArguments(args []string) ([]string, error) {
	if len(args) < 7 || args[2] != guardianlaunchproject.IDOption || len(args[3]) > controlrecord.MaxControlRecordSize {
		return nil, task.ErrEvidenceFault
	}
	var err error
	p.projectFD, err = strconv.Atoi(args[1])
	if err != nil || p.projectFD < 3 || p.projectFD == p.gateFD {
		return nil, task.ErrEvidenceFault
	}
	if err = controlrecord.DecodeStrict([]byte(args[3]), &p.project); err != nil || !guardianlaunchproject.ValidIdentity(p.project) {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return args[4:], nil
}
