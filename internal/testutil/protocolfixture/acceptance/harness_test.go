package acceptance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	handshake "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/rendezvous"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/testfile"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

var fixtureBinPath string

// TestMain owns the suite binary. A process owner can retain that binary when
// its sole Wait remains unresolved; concurrent cases can only set this flag.
var retainFixtureSuite atomic.Bool

func TestMain(m *testing.M) {
	temp, err := os.MkdirTemp("", "protocolfixture-suite-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fixtureBinPath = filepath.Join(temp, "protocolfixture")
	command := exec.Command("go", "build", "-buildvcs=false", "-o", fixtureBinPath, "..")
	code := 1
	if output, buildErr := command.CombinedOutput(); buildErr != nil {
		fmt.Fprintf(os.Stderr, "fixture build: %v\n%s", buildErr, output)
	} else {
		code = m.Run()
	}
	if retainFixtureSuite.Load() {
		fmt.Fprintf(os.Stderr, "unjoined fixture process; retained suite binary %s\n", temp)
		code = 1
	} else if removeErr := os.RemoveAll(temp); removeErr != nil {
		fmt.Fprintf(os.Stderr, "fixture binary cleanup: %v\n", removeErr)
		code = 1
	}
	os.Exit(code)
}

type (
	fixtureCase struct {
		root, id, brief, cwd, sink, base string
		retain                           bool
	}
	fixtureResult struct {
		stdout, stderr string
		code           int
	}
)

func newCase(t *testing.T) *fixtureCase {
	t.Helper()
	base, err := os.MkdirTemp("", "protocolfixture-case-*")
	if err != nil {
		t.Fatal(err)
	}
	c := &fixtureCase{base: base}
	t.Cleanup(func() {
		if c.retain {
			t.Errorf("fixture process closure unverified; retained %s", c.base)
			return
		}
		if cleanupErr := os.RemoveAll(c.base); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	id, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	c.root, c.id, c.brief, c.cwd, c.sink = filepath.Join(base, "store"), id, filepath.Join(base, "brief.md"), filepath.Join(base, "workspace"), filepath.Join(base, "sink.log")
	if err := os.Mkdir(c.cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, c.brief, []byte("test brief\n"))
	testfile.Write(t, c.sink, nil)
	t.Cleanup(func() { c.logInventory(t) })
	return c
}

func (c *fixtureCase) logInventory(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(c.root); errors.Is(err, os.ErrNotExist) {
		t.Logf("store inventory: root absent %q", c.root)
		return
	}
	if err := filepath.WalkDir(c.root, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		snapshot(t, path)
		return nil
	}); err != nil {
		t.Errorf("recording store inventory: %v", err)
	}
	snapshot(t, c.sink)
}

func (c *fixtureCase) args(command string, args ...string) []string {
	prefix := []string{command, "-root", c.root}
	if command != "scavenge" {
		prefix = append(prefix, "-task-id", c.id)
	}
	return append(prefix, args...)
}

func executeTestFixture(t *testing.T, args ...string) fixtureResult {
	t.Helper()
	cmd := exec.Command(fixtureBinPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := fixtureResult{stdout: stdout.String(), stderr: stderr.String(), code: processExit(t, err)}
	logFixtureResult(t, cmd, result)
	return result
}

func logFixtureResult(t *testing.T, cmd *exec.Cmd, result fixtureResult) {
	t.Helper()
	controlOutput := result.stdout
	if len(controlOutput) > 32*1024 {
		controlOutput = "large output omitted; exact length and digest retained"
	}
	t.Logf("fixture pid=%d args=%q exit=%d stdout_bytes=%d stdout_sha256=%s stdout=%q stderr=%q", cmd.Process.Pid, cmd.Args, result.code, len(result.stdout), taskdigest.ComputeSHA256([]byte(result.stdout)), controlOutput, result.stderr)
}

func processExit(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		t.Fatalf("starting/waiting for finite fixture: %v", err)
	}
	return exited.ExitCode()
}

func (c *fixtureCase) run(t *testing.T, want int, command string, args ...string) fixtureResult {
	t.Helper()
	result := executeTestFixture(t, c.args(command, args...)...)
	if result.code != want {
		t.Fatalf("%s exit=%d want=%d stdout=%s stderr=%s", command, result.code, want, result.stdout, result.stderr)
	}
	return result
}

func (c *fixtureCase) prepare(t *testing.T, extra ...string) {
	t.Helper()
	c.run(t, 0, "prepare", append([]string{"-canonical-cwd", c.cwd, "-brief-file", c.brief}, extra...)...)
}

func (c *fixtureCase) admit(t *testing.T) {
	t.Helper()
	c.run(t, 0, "claim", "-kind", "admission", "-fake-sink-event", c.sink)
}

func (c *fixtureCase) seal(t *testing.T, content string, extra ...string) {
	t.Helper()
	c.run(t, 0, "seal", append([]string{"-raw-stdout", content, "-fake-sink-event", c.sink}, extra...)...)
}

func preparedCase(t *testing.T) *fixtureCase {
	t.Helper()
	c := newCase(t)
	c.prepare(t)
	c.admit(t)
	return c
}

func sealedCase(t *testing.T, content string) *fixtureCase {
	t.Helper()
	c := preparedCase(t)
	c.seal(t, content)
	return c
}
func (c *fixtureCase) path(name string) string { return filepath.Join(c.root, "tasks", c.id, name) }

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected absent %s: %v", path, err)
	}
}

type fileSnapshot struct {
	data []byte
	info os.FileInfo
}

func snapshot(t *testing.T, path string) fileSnapshot {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	switch {
	case info.Mode().IsRegular():
		data = readTestFile(t, path)
	case info.Mode()&os.ModeSymlink != 0:
		target, readErr := os.Readlink(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		data = []byte(target)
	}
	t.Logf("snapshot path=%q mode=%s bytes=%d sha256=%s identity=%+v", path, info.Mode(), len(data), taskdigest.ComputeSHA256(data), info.Sys())
	return fileSnapshot{data: data, info: info}
}

func assertSnapshot(t *testing.T, path string, before fileSnapshot) {
	t.Helper()
	after := snapshot(t, path)
	if !os.SameFile(before.info, after.info) || before.info.Mode() != after.info.Mode() || !bytes.Equal(before.data, after.data) {
		t.Fatalf("immutable file changed: %s", path)
	}
}

func (c *fixtureCase) sinkCount(t *testing.T, event string) int {
	t.Helper()
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(readTestFile(t, c.sink))), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) != 3 || parts[2] != c.id {
			t.Fatalf("malformed sink entry: %q", line)
		}
		if _, err := strconv.Atoi(parts[0]); err != nil {
			t.Fatal(err)
		}
		if parts[1] == event {
			count++
		}
	}
	return count
}

func (c *fixtureCase) assertSink(t *testing.T, event string, want int) {
	t.Helper()
	if n := c.sinkCount(t, event); n != want {
		t.Fatalf("%s count=%d want=%d", event, n, want)
	}
}

func (c *fixtureCase) inspect(t *testing.T, want task.Publication) taskfacts.TaskInspection {
	t.Helper()
	result := c.run(t, 0, "inspect")
	var observation taskfacts.TaskInspection
	if err := json.Unmarshal([]byte(result.stdout), &observation); err != nil {
		t.Fatal(err)
	}
	if observation.Publication != want {
		t.Fatalf("publication=%s want=%s: %s", observation.Publication, want, result.stdout)
	}
	return observation
}

func (c *fixtureCase) collectExact(t *testing.T, content string, verdict string) {
	t.Helper()
	before := snapshot(t, c.sink)
	result := c.run(t, 0, "collect", "-raw-output")
	if result.stdout != content {
		t.Fatalf("raw result differs: got=%q want=%q", result.stdout, content)
	}
	var record taskoutcome.OutcomeRecord
	if err := controlrecord.DecodeStrict(readTestFile(t, c.path("outcome.json")), &record); err != nil {
		t.Fatal(err)
	}
	if record.Verdict != verdict || record.Payload.Length != int64(len(content)) || record.Payload.SHA256 != taskdigest.ComputeSHA256([]byte(content)) {
		t.Fatalf("incorrect terminal descriptor: %+v", record)
	}
	assertSnapshot(t, c.sink, before)
}

func assertCheckpoint(t *testing.T, path, point string) int {
	t.Helper()
	return awaitCheckpoint(t, path, point, 0)
}

func awaitCheckpoint(t *testing.T, path, point string, expectedPID int) int {
	t.Helper()
	pid, err := handshake.Wait(path, point, expectedPID, 12*time.Second)
	if err != nil {
		t.Fatalf("checkpoint %q not observed at %q: %v", point, path, err)
	}
	t.Logf("checkpoint pid=%d point=%q path=%q", pid, point, path)
	return pid
}

func (c *fixtureCase) crash(t *testing.T, point, command string, args ...string) string {
	t.Helper()
	rv := filepath.Join(t.TempDir(), "checkpoint")
	extra := append(args, "-checkpoint", point, "-rendezvous", rv)
	c.run(t, 3, command, extra...)
	assertCheckpoint(t, rv, point)
	return rv
}

func assertEventOrder(t *testing.T, path string, expected ...string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(readTestFile(t, path))), "\n")
	t.Logf("ordered trace path=%q events=%q", path, lines)
	next := 0
	for _, line := range lines {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			t.Fatalf("malformed event: %q", line)
		}
		if next < len(expected) && parts[1]+":"+parts[2] == expected[next] {
			next++
		}
	}
	if next != len(expected) {
		t.Fatalf("missing/out-of-order event %q in %v", expected[next], lines)
	}
}

type fixtureProcess struct {
	owner          *fixtureCase
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
	done           chan struct{}
	err            error
	want           int
	finished       bool
	release        string
}

func (c *fixtureCase) startFixture(t *testing.T, want int, release string, args ...string) *fixtureProcess {
	t.Helper()
	p := &fixtureProcess{owner: c, cmd: exec.Command(fixtureBinPath, args...), done: make(chan struct{}), want: want, release: release}
	p.cmd.Stdout = &p.stdout
	p.cmd.Stderr = &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		if !p.finished {
			if p.release != "" {
				if err := os.WriteFile(p.release, []byte("release\n"), 0o600); err != nil {
					t.Errorf("release finite fixture: %v", err)
				}
			}
			p.wait(t)
		}
	})
	return p
}

func (p *fixtureProcess) wait(t *testing.T) fixtureResult {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(hanglimit.Duration):
		p.owner.retain = true
		retainFixtureSuite.Store(true)
		t.Fatalf("finite fixture PID%d did not exit; args=%v", p.cmd.Process.Pid, p.cmd.Args)
	}
	p.finished = true
	result := fixtureResult{stdout: p.stdout.String(), stderr: p.stderr.String(), code: processExit(t, p.err)}
	logFixtureResult(t, p.cmd, result)
	if result.code != p.want {
		t.Fatalf("finite fixture exit=%d want=%d stdout=%s stderr=%s", result.code, p.want, result.stdout, result.stderr)
	}
	return result
}

func (p *fixtureProcess) releaseAndWait(t *testing.T) fixtureResult {
	t.Helper()
	if err := os.WriteFile(p.release, []byte("release\n"), 0o600); err != nil {
		t.Errorf("release finite fixture: %v", err)
	}
	return p.wait(t)
}

func (c *fixtureCase) hold(t *testing.T, point, command string, args ...string) (*fixtureProcess, string) {
	t.Helper()
	base, err := os.MkdirTemp(c.base, "hold-*")
	if err != nil {
		t.Fatal(err)
	}
	rv := filepath.Join(base, "ready")
	release := filepath.Join(base, "release")
	args = append(args, "-checkpoint", point, "-rendezvous", rv, "-release-file", release)
	p := c.startFixture(t, 0, release, c.args(command, args...)...)
	awaitCheckpoint(t, rv, point, p.cmd.Process.Pid)
	return p, rv
}

func capturePresent(t *testing.T, paths ...string) map[string]fileSnapshot {
	t.Helper()
	saved := make(map[string]fileSnapshot)
	for _, path := range paths {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		saved[path] = snapshot(t, path)
	}
	return saved
}
