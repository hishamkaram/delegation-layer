package projectfixture

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"

	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	guardianlaunchproject "github.com/hishamkaram/delegation-layer/internal/guardian/launchproject"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
)

// This fixture exercises the real child launch gate and execution's retained
// directory port. It is not an authenticated guardian or native scope proof.
type Gate struct {
	Runner         string
	fault          error
	projectStarts  atomic.Int32
	ordinaryStarts atomic.Int32
}

func (l *Gate) StartCommand(_ *exec.Cmd, start func() error) error {
	l.ordinaryStarts.Add(1)
	return start()
}

func (l *Gate) StartProjectCommand(command *exec.Cmd, directory *os.File, launch taskconnector.ProjectLaunchContext, start func() error) error {
	l.projectStarts.Add(1)
	gate, err := guardianlaunchgate.NewLaunchGateFactory(l.Runner)(command, &guardianlaunchproject.ProjectDirectory{File: directory, Context: launch})
	if err != nil {
		return err
	}
	startErr := start()
	gateErr := gate.Started(startErr)
	if startErr != nil {
		return errors.Join(startErr, gateErr, gate.Abort())
	}
	// Successful native Start retains execution's one Wait even if the gate
	// release fails. Report that ancillary fault only after Wait.
	l.fault = errors.Join(l.fault, gateErr, gate.Release())
	return nil
}

func (l *Gate) FinishCommand(context.Context, *exec.Cmd) error {
	return l.fault
}
func (*Gate) Terminate(context.Context) error   { return nil }
func (l *Gate) CloseTask(context.Context) error { return l.fault }

func (l *Gate) OrdinaryStarts() int32 { return l.ordinaryStarts.Load() }
func (l *Gate) ProjectStarts() int32  { return l.projectStarts.Load() }
