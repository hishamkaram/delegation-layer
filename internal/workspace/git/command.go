package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitenv"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

var errGitRunnerRequired = errors.New("git command runner is required")

// ValidateEnvironment validates the same snapshot used to construct commands.
func (g Git) ValidateEnvironment() error {
	return gitenv.Validate(g.environment())
}

func (g Git) environment() []string {
	if g.Environment != nil {
		return g.Environment
	}
	return os.Environ()
}

func (g Git) executable() string {
	if g.Executable == "" {
		return defaultGitExecutable
	}
	return g.Executable
}

func (g Git) run(ctx context.Context, directory string, args []string, overrides map[string]string, stdin io.Reader, stdout, stderr io.Writer) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil command context"))
	}
	if g.Runner == nil {
		return errGitRunnerRequired
	}
	if directory == "" {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("empty git command directory"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	env, err := gitenv.Build(g.environment(), overrides)
	if err != nil {
		return err
	}
	commandArgs := make([]string, 1, len(args)+2)
	commandArgs[0] = "-C"
	commandArgs = append(commandArgs, directory)
	commandArgs = append(commandArgs, args...)
	executable, err := pathsearch.LookPath(g.executable(), env)
	if err != nil {
		return fmt.Errorf("resolve Git executable: %w", err)
	}
	// Path is the selected lookup result as is; exec.Command would search the
	// process PATH again for a bare name. Args[0] stays the requested program.
	command := &exec.Cmd{Path: executable, Args: append([]string{g.executable()}, commandArgs...)}
	command.Dir = directory
	command.Env = env
	command.Stdin = stdin
	var boundedStderr *boundedBuffer
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		boundedStderr = &boundedBuffer{limit: 64 * 1024}
		stderr = boundedStderr
	}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := g.Runner.Run(ctx, command); err != nil {
		if boundedStderr != nil {
			err = gitCommandErrorWithBoundedStderr(err, boundedStderr)
		}
		return fmt.Errorf("git %s: %w", strings.Join(commandArgs, " "), err)
	}
	return nil
}

func (g Git) runOutput(ctx context.Context, directory string, args []string, overrides map[string]string, stdin io.Reader) ([]byte, []byte, error) {
	stdout := &boundedBuffer{limit: 64 * 1024}
	stderr := &boundedBuffer{limit: 64 * 1024}
	err := g.run(ctx, directory, args, overrides, stdin, stdout, stderr)
	if stdout.exceeded || stderr.exceeded {
		err = errors.Join(err, errors.New("git command output exceeded the scalar bound"))
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

func (g Git) runScalar(ctx context.Context, directory string, args []string, overrides map[string]string) (string, error) {
	stdout, stderr, err := g.runOutput(ctx, directory, args, overrides, nil)
	if err != nil {
		return "", gitresult.WithStderr(err, stderr)
	}
	return gitresult.TrimNewline(string(stdout)), nil
}

// readRecordOutput keeps bulk Git inventories out of the scalar buffer. The
// injected runner still owns execution; this helper owns only its scratch file.
func (g Git) readRecordOutput(ctx context.Context, directory string, args []string, read func(io.Reader) error) (diagnostic []byte, resultErr error) {
	file, err := os.CreateTemp("", "delegate-git-records-")
	if err != nil {
		return nil, fmt.Errorf("create Git record scratch: %w", err)
	}
	path := file.Name()
	defer func() { resultErr = errors.Join(resultErr, file.Close(), os.Remove(path)) }()
	stderr := &boundedBuffer{limit: 64 * 1024}
	if err = g.run(ctx, directory, args, nil, nil, file, stderr); err != nil {
		return stderr.Bytes(), gitresult.WithStderr(err, stderr.Bytes())
	}
	if stderr.exceeded {
		return stderr.Bytes(), errors.New("Git record command stderr exceeded the scalar bound")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return stderr.Bytes(), fmt.Errorf("rewind Git record scratch: %w", err)
	}
	return stderr.Bytes(), read(file)
}

const gitStderrTruncationMarker = "[git stderr truncated at 65536 bytes]"

func gitCommandErrorWithBoundedStderr(err error, stderr *boundedBuffer) error {
	diagnostic := stderr.Bytes()
	if stderr.exceeded {
		diagnostic = make([]byte, 0, len(diagnostic)+len(gitStderrTruncationMarker)+1)
		diagnostic = append(diagnostic, stderr.Bytes()...)
		diagnostic = append(diagnostic, '\n')
		diagnostic = append(diagnostic, gitStderrTruncationMarker...)
	}
	return gitresult.WithStderr(err, diagnostic)
}

type boundedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	if b.limit < 0 {
		return len(data), nil
	}
	remaining := b.limit - b.Len()
	if remaining > 0 {
		if remaining > len(data) {
			remaining = len(data)
		}
		_, writeErr := b.Buffer.Write(data[:remaining])
		if writeErr != nil {
			return 0, writeErr
		}
	}
	if len(data) > remaining {
		b.exceeded = true
	}
	return len(data), nil
}

type presenceWriter struct {
	seen bool
}

func (w *presenceWriter) Write(data []byte) (int, error) {
	if len(data) != 0 {
		w.seen = true
	}
	return len(data), nil
}
