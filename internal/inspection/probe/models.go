package probe

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/catalog"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/protocol"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

type modelCommandResult struct {
	stdout, stderr []byte
	success        bool
}

func inspectModels(scope execution.PreflightScope, definition providerinspection.InspectionDefinition) (json.RawMessage, error) {
	if definition.Models == nil {
		return nil, probefault.ErrNative
	}
	probe := providerinspection.RuntimeProbeDefinition{
		Executable: definition.Executable, Directory: definition.Directory, Environment: slices.Clone(definition.Environment),
		HelpArgs:      append([]string(nil), definition.Models.Capability.HelpArgs...),
		RequiredFlags: append([]string(nil), definition.Models.Capability.RequiredFlags...),
	}
	_, help, err := inspectRuntimeWithHelp(scope, probe, definition.OutputLimit)
	if err != nil {
		return nil, err
	}
	defer clear(help)
	exchange, err := protocol.New(definition.Models.NewExchange)
	if err != nil {
		return nil, err
	}
	output, err := runModelCommand(scope, definition, definition.Models.Arguments, exchange, nativeHooks{})
	if err != nil {
		return nil, err
	}
	defer clear(output.stdout)
	defer clear(output.stderr)
	if scope.Authorize() != nil {
		return nil, probefault.ErrNative
	}
	return catalog.Project(definition.Models, output.stdout, output.stderr, help, output.success)
}

// Discovery uses the same supervisor lifetime as native inspection. Closing
// stdin ends a metadata exchange; deadline stopping belongs to Pueue.
func runModelCommand(scope execution.PreflightScope, definition providerinspection.InspectionDefinition, args []string, exchange providermodels.ModelExchange, hooks nativeHooks) (modelCommandResult, error) {
	ctx := scope.Context()
	if ctx == nil || scope.Authorize() != nil {
		return modelCommandResult{}, probefault.ErrNative
	}
	environment, err := scope.PrepareEnvironment(definition.Environment)
	if err != nil {
		return modelCommandResult{}, probefault.ErrNative
	}
	stdout, err := newNativeStream(definition.OutputLimit, true)
	if err != nil {
		return modelCommandResult{}, err
	}
	stderr, err := newNativeStream(definition.OutputLimit, true)
	if err != nil {
		stdout.discard()
		return modelCommandResult{}, err
	}
	cmd := newProviderCommand(definition.Executable, definition.Directory, environment, args...)
	cmd.Stdout, cmd.Stderr = stdout.writer, stderr.writer
	input, err := startModelCapture(stdout, stderr, exchange)
	if err != nil {
		stdout.discard()
		stderr.discard()
		return modelCommandResult{}, err
	}
	if input != nil {
		cmd.Stdin = input
	}
	started := false
	startErr := scope.StartCommand(cmd, func() error {
		commandErr := hooks.startCommand(cmd)
		started = commandErr == nil
		return commandErr
	})
	closeErr := errors.Join(stdout.writer.Close(), stderr.writer.Close())
	if input != nil {
		closeErr = errors.Join(closeErr, input.Close())
	}
	var waitErr, finishErr error
	// Preserve the owned Wait after a later scope cleanup/control failure.
	if started {
		waitErr = hooks.waitCommand(cmd)
		finishErr = scope.FinishCommand(cmd)
	}
	if startErr == nil && !started {
		startErr = probefault.ErrNative
	}
	stdoutErr, stderrErr := <-stdout.done, <-stderr.done
	if errors.Join(startErr, closeErr, finishErr, stdoutErr, stderrErr, ctx.Err()) != nil {
		clear(stdout.buffer.bytes)
		clear(stderr.buffer.bytes)
		return modelCommandResult{}, probefault.ErrNative
	}
	return modelCommandResult{stdout: stdout.buffer.bytes, stderr: stderr.buffer.bytes, success: waitErr == nil}, nil
}

func startModelCapture(stdout, stderr *nativeStream, exchange providermodels.ModelExchange) (*os.File, error) {
	if exchange == nil {
		go stdout.drain()
		go stderr.drain()
		return nil, nil
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, probefault.ErrNative
	}
	go stdout.exchange(exchange, writer)
	go stderr.drain()
	return reader, nil
}

func (s *nativeStream) exchange(exchange providermodels.ModelExchange, input *os.File) {
	protocolErr := protocol.Run(exchange, io.TeeReader(io.LimitReader(s.reader, providerinspection.MaxInspectionOutput+1), &s.buffer), input)
	closeInputErr := input.Close()
	// Drain even after a malformed reply so an output-heavy helper cannot
	// deadlock while the supervisor owns its lifetime.
	_, drainErr := io.Copy(&s.buffer, s.reader)
	closeErr := s.reader.Close()
	if s.buffer.overflow || errors.Join(protocolErr, closeInputErr, drainErr, closeErr) != nil {
		s.done <- probefault.ErrNative
		return
	}
	s.done <- nil
}
