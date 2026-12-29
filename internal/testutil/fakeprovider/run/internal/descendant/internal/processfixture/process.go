// Package processfixture retains natural closure evidence for a compiled parent-exit fixture.
package processfixture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Process retains the parent's one Wait, both file drains and the exact
// child identity through a failed observation or an early test exit.
type Process struct {
	directory  *fixturepath.Directory
	rendezvous string
	child      process.ProcessRef
	started    bool
	released   bool
	parentDone chan struct{}
	parentErr  error
	stdoutDone chan struct{}
	stdout     compiledOutput
	stderrDone chan struct{}
	stderrErr  error
	answerSeen chan struct{}
}

func New(t *testing.T) *Process {
	t.Helper()
	directory, err := fixturepath.Temporary("provider-child-")
	p := &Process{directory: directory, rendezvous: filepath.Join(directory.Path(), "child-rendezvous")}
	t.Cleanup(func() {
		var closureErr error
		if p.started {
			ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
			defer cancel()
			closureErr = p.finish(ctx)
		}
		if cleanupErr := errors.Join(closureErr, directory.Finish(closureErr == nil)); cleanupErr != nil {
			t.Errorf("cleaning up compiled fixture %s: %v", directory.Path(), cleanupErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *Process) Dir() string        { return p.directory.Path() }
func (p *Process) Rendezvous() string { return p.rendezvous }

func (p *Process) Start(t *testing.T, binary, workdir, configPath string, argv []string) {
	t.Helper()
	if p.started {
		t.Fatal("fixture already started")
	}
	cmd := exec.Command(binary, append([]string{configPath}, argv...)...)
	cmd.Dir = workdir
	cmd.Stdin = strings.NewReader("brief")
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		closeTestFiles(t, stdoutReader, stdoutWriter)
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = stdoutWriter, stderrWriter
	if err = cmd.Start(); err != nil {
		closeTestFiles(t, stdoutReader, stdoutWriter, stderrReader, stderrWriter)
		t.Fatal(err)
	}
	p.started = true
	p.answerSeen = make(chan struct{})
	p.stdoutDone, p.stderrDone, p.parentDone = make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(p.stdoutDone)
		p.stdout = readCompiledOutput(stdoutReader, p.answerSeen)
	}()
	go func() {
		defer close(p.stderrDone)
		_, readErr := io.Copy(io.Discard, stderrReader)
		p.stderrErr = errors.Join(readErr, stderrReader.Close())
	}()
	go func() {
		defer close(p.parentDone)
		p.parentErr = cmd.Wait()
	}()
	closeTestFiles(t, stdoutWriter, stderrWriter)
}

func closeTestFiles(t *testing.T, files ...*os.File) {
	t.Helper()
	for _, file := range files {
		if err := file.Close(); err != nil {
			t.Errorf("closing test pipe: %v", err)
		}
	}
}

// Observe takes the live identity from the child's own atomic rendezvous.
func (p *Process) Observe(timeout time.Duration) (int, error) {
	if p.child.PID() != 0 {
		return p.child.PID(), nil
	}
	path := p.rendezvous + ".waiting"
	if err := waitForFixtureFile(path, timeout); err != nil {
		return 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	raw, ok := strings.CutSuffix(string(data), ":waiting\n")
	pid, parseErr := strconv.Atoi(raw)
	if !ok || parseErr != nil || pid <= 1 {
		return 0, fmt.Errorf("invalid waiting receipt %q", data)
	}
	p.child, err = processwatch.ObserveProcess(pid)
	return p.child.PID(), err
}

func (p *Process) AwaitParent(ctx context.Context) error {
	select {
	case <-p.parentDone:
		return p.parentErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release requires a live, unchanged child after the parent has been reaped.
func (p *Process) Release() error {
	if p.released {
		return nil
	}
	select {
	case <-p.parentDone:
		var exited *exec.ExitError
		if p.parentErr != nil && !errors.As(p.parentErr, &exited) {
			return p.parentErr
		}
	default:
		return errors.New("parent has not been reaped")
	}
	present, err := processwatch.ProcessPresent(p.child)
	if err != nil || !present {
		return errors.Join(errors.New("child absent before release"), err)
	}
	if err := p.directory.Write(filepath.Base(p.rendezvous)+".release", []byte("release\n")); err != nil {
		return err
	}
	p.released = true
	return nil
}

// Output is repeatable: a timed out observer cannot consume or discard
// the results cleanup will need. EOF is not proof of child termination.
func (p *Process) Output(ctx context.Context) ([]byte, error) {
	for _, done := range []chan struct{}{p.stdoutDone, p.stderrDone} {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	closed := processwatch.WaitProcessAbsent(ctx, p.child)
	return bytes.Clone(p.stdout.data), errors.Join(p.stdout.err, p.stderrErr, closed)
}

func (p *Process) finish(ctx context.Context) error {
	// The child has a ten-second backstop. Give it time to finish even
	// when the release write itself fails.
	_, identityErr := p.Observe(hanglimit.Duration)
	parentErr := p.AwaitParent(ctx)
	releaseErr := p.Release()
	_, drainErr := p.Output(ctx)
	return errors.Join(identityErr, parentErr, releaseErr, drainErr)
}

func (p *Process) AnswerBeforeRelease(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.answerSeen:
		return true
	case <-timer.C:
		return false
	}
}

type compiledOutput struct {
	data []byte
	err  error
}

func readCompiledOutput(reader *os.File, answerSeen chan<- struct{}) compiledOutput {
	var data bytes.Buffer
	buf := make([]byte, 4096)
	answerReported := false
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			_, _ = data.Write(buf[:n])
			if !answerReported && bytes.Contains(data.Bytes(), []byte(`"type":"answer_chunk"`)) {
				close(answerSeen)
				answerReported = true
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return compiledOutput{data: data.Bytes(), err: errors.Join(err, reader.Close())}
		}
	}
}

func waitForFixtureFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("fixture file %s did not appear within %s", path, timeout)
		}
		timer := time.NewTimer(remaining)
		select {
		case <-timer.C:
			return fmt.Errorf("fixture file %s did not appear within %s", path, timeout)
		case <-time.After(5 * time.Millisecond):
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}
