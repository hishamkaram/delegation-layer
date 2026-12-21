package probe

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/capability"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

type capabilityOutput struct {
	stdout []byte
	stderr []byte
}

// InspectRuntime runs the common help capability check inside the
// already-supervised inspection lifetime. It performs no local cancellation:
// every started command and both capture streams are joined before returning.
func InspectRuntime(scope execution.PreflightScope, definition providerinspection.RuntimeProbeDefinition, outputLimit int64) (providerfacts.RuntimeFacts, error) {
	facts, help, err := inspectRuntimeWithHelp(scope, definition, outputLimit)
	clear(help)
	return facts, err
}

// inspectRuntimeWithHelp performs the common capability check and returns the
// bounded help stream to a caller that needs to project metadata from it. The
// caller owns the returned buffer and must clear it after projection.
//
// The facts name the installed executable only. No version command runs and
// the provider's bytes are never read: the required help exchange is the only
// provider process, and it exposes no bounded version observation.
func inspectRuntimeWithHelp(scope execution.PreflightScope, definition providerinspection.RuntimeProbeDefinition, outputLimit int64) (providerfacts.RuntimeFacts, []byte, error) {
	if scope.Context() == nil || scope.Authorize() != nil || outputLimit <= 0 || outputLimit > providerinspection.MaxInspectionOutput {
		return providerfacts.RuntimeFacts{}, nil, capability.Failure("inspection-scope-unavailable")
	}
	facts := providerfacts.RuntimeFacts{Executable: definition.Executable}
	if err := providerfacts.ValidateRuntimeFacts(facts); err != nil {
		return providerfacts.RuntimeFacts{}, nil, capability.Failure("invalid-runtime-facts")
	}
	help, err := inspectRuntimeHelp(scope, definition, outputLimit)
	if err != nil {
		return providerfacts.RuntimeFacts{}, nil, err
	}
	return facts, help, nil
}

func inspectRuntimeHelp(scope execution.PreflightScope, definition providerinspection.RuntimeProbeDefinition, outputLimit int64) ([]byte, error) {
	helpArgs := append(append([]string(nil), definition.HelpArgs...), "--help")
	help, err := runCapabilityCommand(scope, definition, outputLimit, helpArgs...)
	if err != nil {
		return nil, capability.Failure("help-command")
	}
	defer clear(help.stdout)
	defer clear(help.stderr)
	return capability.Help(definition.RequiredFlags, help.stdout, help.stderr)
}

func runCapabilityCommand(scope execution.PreflightScope, definition providerinspection.RuntimeProbeDefinition, outputLimit int64, args ...string) (capabilityOutput, error) {
	ctx := scope.Context()
	if ctx == nil || ctx.Err() != nil || scope.Authorize() != nil {
		return capabilityOutput{}, capability.Failure("inspection-scope-expired")
	}
	environment, err := scope.PrepareEnvironment(definition.Environment)
	if err != nil {
		return capabilityOutput{}, capability.Failure("launch-environment-unavailable")
	}
	stdout, err := newNativeStream(outputLimit, true)
	if err != nil {
		return capabilityOutput{}, capability.Failure("stdout-capture-unavailable")
	}
	stderr, err := newNativeStream(outputLimit, true)
	if err != nil {
		stdout.discard()
		return capabilityOutput{}, capability.Failure("stderr-capture-unavailable")
	}
	cmd := newProviderCommand(definition.Executable, definition.Directory, environment, args...)
	cmd.Stdout, cmd.Stderr = stdout.writer, stderr.writer
	go stdout.drain()
	go stderr.drain()
	started := false
	startErr := scope.StartCommand(cmd, func() error {
		commandErr := cmd.Start()
		started = commandErr == nil
		return commandErr
	})
	closeErr := errors.Join(stdout.writer.Close(), stderr.writer.Close())
	var waitErr error
	// Scope cleanup can fail after native Start. That error never transfers
	// ownership of the command's sole Wait, FinishCommand or capture joins.
	if started {
		waitErr = cmd.Wait()
		waitErr = errors.Join(waitErr, scope.FinishCommand(cmd))
		if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			waitErr = errors.Join(waitErr, capability.Failure(""))
		}
	}
	if startErr == nil && !started {
		startErr = capability.Failure("")
	}
	stdoutErr, stderrErr := <-stdout.done, <-stderr.done
	if joined := errors.Join(startErr, closeErr, waitErr, stdoutErr, stderrErr, ctx.Err()); joined != nil {
		clear(stdout.buffer.bytes)
		clear(stderr.buffer.bytes)
		return capabilityOutput{}, capability.Failure("capability-command-failed")
	}
	return capabilityOutput{stdout: stdout.buffer.bytes, stderr: stderr.buffer.bytes}, nil
}
