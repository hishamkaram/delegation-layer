package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
)

// verifyManagedCheckout runs the verification command in the worker's captured
// environment, with the native working directory entries of an inherited
// environment.
func verifyManagedCheckout(scope execution.PreflightScope, store *taskdir.Store, resource *workspaceresource.Resource, request workspace.OperationRequest, environment []string) (exit *int, artifacts []artifactcontract.Artifact, resultErr error) {
	if len(request.Arguments) == 0 {
		return nil, nil, taskfault.ErrIdentityMismatch
	}
	checkout, err := wscheckout.RegisteredExecutionCheckout(scope.Context(), resource)
	if err != nil {
		return nil, nil, err
	}
	scratch := workspaceoperation.ScratchPath(store.Root, request.OperationID)
	if err = os.MkdirAll(scratch, 0o700); err != nil {
		return nil, nil, err
	}
	stdout, err := newWorkspaceDiagnostic(scratch, "stdout")
	if err != nil {
		return nil, nil, err
	}
	stderr, err := newWorkspaceDiagnostic(scratch, "stderr")
	if err != nil {
		return nil, nil, errors.Join(err, stdout.Close())
	}
	command := verificationCommand(request.Arguments, checkout.Workdir, environment)
	command.Stdout, command.Stderr = stdout, stderr
	commandErr := (workspaceCommandRunner{scope: scope, environment: slices.Clone(environment)}).Run(scope.Context(), command)
	closeErr := errors.Join(stdout.Close(), stderr.Close())
	code := 0
	if commandErr != nil {
		exitError, exitErr := workspaceCommandExit(commandErr)
		if exitErr != nil {
			return nil, nil, errors.Join(exitErr, closeErr)
		}
		if exitError == nil {
			return nil, nil, errors.Join(commandErr, closeErr)
		}
		code = exitError.ExitCode()
	}
	if closeErr != nil {
		return nil, nil, closeErr
	}
	return &code, []artifactcontract.Artifact{stdout.Artifact(), stderr.Artifact()}, nil
}

// verificationCommand builds the command as exec.Command does, except that a
// bare program name is resolved only in the captured environment; exec.Command
// would search the process PATH, including again for a bare candidate. As in
// exec.Command, an explicit path is left for the kernel to resolve against the
// checkout directory, and a lookup failure stays in Err for Start to report.
func verificationCommand(arguments []string, directory string, environment []string) *exec.Cmd {
	command := &exec.Cmd{Path: arguments[0], Args: slices.Clone(arguments), Dir: directory, Env: commandenv.Inherited(environment, directory)}
	if filepath.Base(arguments[0]) == arguments[0] {
		path, err := pathsearch.LookPath(arguments[0], environment)
		if path != "" {
			command.Path = path
		}
		command.Err = err
	}
	return command
}

type workspaceJoinedError interface {
	Unwrap() []error
}

func workspaceCommandExit(commandErr error) (*exec.ExitError, error) {
	var exitErr *exec.ExitError
	if !errors.As(commandErr, &exitErr) {
		return nil, commandErr
	}
	var combined workspaceJoinedError
	if errors.As(commandErr, &combined) {
		return nil, commandErr
	}
	return exitErr, nil
}

// workspaceDiagnostic keeps a bounded prefix while consuming every byte. Its
// descriptor explicitly distinguishes truncation from complete command output.
type workspaceDiagnostic struct {
	file      *os.File
	name      string
	digest    hash.Hash
	length    int64
	truncated bool
	fault     error
}

func newWorkspaceDiagnostic(directory, name string) (*workspaceDiagnostic, error) {
	file, err := os.OpenFile(filepath.Join(directory, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &workspaceDiagnostic{file: file, name: name, digest: sha256.New()}, nil
}

func (w *workspaceDiagnostic) Write(data []byte) (int, error) {
	if w.fault != nil {
		return len(data), w.fault
	}
	keep := min(int64(len(data)), artifactcontract.ArtifactLimit-w.length)
	if keep < int64(len(data)) {
		w.truncated = true
	}
	if keep != 0 {
		written, err := w.file.Write(data[:keep])
		if written > 0 {
			_, digestErr := w.digest.Write(data[:written])
			w.length += int64(written)
			err = errors.Join(err, digestErr)
		}
		if err != nil {
			w.fault = err
			return len(data), err
		}
	}
	return len(data), nil
}

func (w *workspaceDiagnostic) Close() error {
	return errors.Join(w.fault, w.file.Sync(), w.file.Close())
}

func (w *workspaceDiagnostic) Artifact() artifactcontract.Artifact {
	return artifactcontract.Artifact{Name: w.name, Length: w.length, SHA256: hex.EncodeToString(w.digest.Sum(nil)), Truncated: w.truncated}
}
