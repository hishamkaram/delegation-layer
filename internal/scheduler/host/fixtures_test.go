package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/jonboulle/clockwork"
	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--host-fixture-child":
			os.Exit(fixtureChild())
		case "--host-fixture-serve":
			os.Exit(fixtureHost())
		case "--host-fixture-fdprobe":
			os.Exit(fixtureFDProbeResult())
		}
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func fixtureConfig(store *taskdir.Store) (Config, error) {
	executable, err := os.Executable()
	if err != nil {
		return Config{}, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return Config{}, err
	}
	directory, err := os.Getwd()
	if err != nil {
		return Config{}, err
	}
	environment := append(os.Environ(), "DL_HOST_ROOT="+store.Root)
	return Config{Store: store, Executable: executable, RunnerExecutable: executable, Args: []string{"--host-fixture-child"}, Environment: environment, Directory: directory}, nil
}

func fixtureChild() (exit int) {
	store, err := taskdir.OpenStore(os.Getenv("DL_HOST_ROOT"))
	if err != nil {
		return 90
	}
	defer func() {
		if store.Close() != nil {
			exit = 91
		}
	}()
	execution, err := scheduler.AcquireOwnerLease(context.Background(), store)
	if errors.Is(err, task.ErrLockBusy) {
		return ChildBusyExitCode
	}
	if err != nil {
		return 92
	}
	defer func() {
		if execution.Close() != nil {
			exit = 93
		}
	}()
	child := ChildConfig{RootID: store.RootID}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, ChildReadFDFlag+"=") {
			child.ReadFD, err = strconv.Atoi(strings.TrimPrefix(arg, ChildReadFDFlag+"="))
		} else if strings.HasPrefix(arg, ChildWriteFDFlag+"=") {
			child.WriteFD, err = strconv.Atoi(strings.TrimPrefix(arg, ChildWriteFDFlag+"="))
		}
		if err != nil {
			return 95
		}
	}
	child.BeforeReady = fixturePreflight
	err = RunChild(context.Background(), child, fixtureRuntime)
	if err != nil {
		return 96
	}
	return 0
}

func fixturePreflight(ctx context.Context) error {
	switch os.Getenv("DL_HOST_MODE") {
	case "permanent":
		return fmt.Errorf("fixture schema fault: %w", protocol.ErrIncompatible)
	case "unready":
		<-ctx.Done()
		return ctx.Err()
	case "transient":
		return errors.New("fixture temporary preflight fault")
	case "gated_permanent":
		directory := os.Getenv("DL_HOST_MARKERS")
		if err := os.WriteFile(filepath.Join(directory, "preflight-entered"), []byte("entered"), 0o600); err != nil {
			return err
		}
		for {
			if _, err := os.Stat(filepath.Join(directory, "preflight-release")); err == nil {
				return protocol.ErrIncompatible
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			timer := time.NewTimer(time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}

func fixtureRuntime(ctx context.Context) error {
	if os.Getenv("DL_HOST_MODE") == "fd_probe" {
		if err := fixtureFDProbe(); err != nil {
			return err
		}
	}
	if os.Getenv("DL_HOST_MODE") == "pueue" {
		if err := fixturePueue(ctx); err != nil {
			return err
		}
	}
	switch os.Getenv("DL_HOST_MODE") {
	case "runtime_cleanup":
		return errors.Join(protocol.ErrCleanupUnresolved, errors.New("fixture retained cleanup owner"))
	case "runtime_cleanup_incompatible":
		return errors.Join(protocol.ErrCleanupUnresolved, fmt.Errorf("fixture joined invariant: %w", protocol.ErrIncompatible))
	case "runtime_permanent":
		return fmt.Errorf("fixture runtime invariant: %w", protocol.ErrIncompatible)
	case "crash":
		os.Exit(23)
	case "exit":
		return nil
	}
	if directory := os.Getenv("DL_HOST_MARKERS"); directory != "" {
		value, present := os.LookupEnv("DL_HOST_VISIBLE")
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		sid, err := unix.Getsid(0)
		if err != nil {
			return err
		}
		content := fmt.Sprintf("%t\n%s\n%s\n%d", present, value, cwd, sid)
		pending := filepath.Join(directory, "context.pending")
		if err = os.WriteFile(pending, []byte(content), 0o600); err != nil {
			return err
		}
		// The final path is the fixture's publication boundary for its reader.
		if err = os.Rename(pending, filepath.Join(directory, "context")); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return nil
}

func fixtureHost() (exit int) {
	store, err := taskdir.OpenStore(os.Getenv("DL_HOST_ROOT"))
	if err != nil {
		return 80
	}
	defer func() {
		if store.Close() != nil {
			exit = 81
		}
	}()
	config, err := fixtureConfig(store)
	if err != nil {
		return 82
	}
	input, err := inheritedPipe(3, "fixture-host-owner", unix.O_RDONLY)
	if err != nil {
		return 83
	}
	ctx, cancel := context.WithCancel(context.Background())
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		var command [1]byte
		if _, readErr := io.ReadFull(input, command[:]); readErr == nil && command[0] == 'x' {
			os.Exit(23)
		}
		cancel()
	}()
	err = Serve(ctx, config)
	cancel()
	closeErr := input.Close()
	<-joined
	if err != nil || closeErr != nil {
		return 84
	}
	return 0
}

func queryFor(t *testing.T, config Config) hostclient.Query {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), config.Store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return hostclient.Query{Store: reader}
}

func testConfig(t *testing.T, mode string) Config {
	t.Helper()
	config, err := fixtureConfig(statefixture.StateStore(t))
	if err != nil {
		t.Fatal(err)
	}
	config.Environment = append(config.Environment, "DL_HOST_MODE="+mode)
	return config
}

// observeCompletedInstallation asks again only while the host reports that its
// bounded installation check is still running, as a busy machine can make it do.
// Any error or completed answer, including a stale available one, is returned.
func observeCompletedInstallation(ctx context.Context, query hostclient.Query) (protocol.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, hanglimit.Duration)
	defer cancel()
	pending := false
	for {
		status, err := hostclient.Observe(ctx, query)
		if err != nil && pending {
			return status, fmt.Errorf("after the host answered installation_probe_pending: %w", err)
		}
		if err != nil || status.Health == nil || status.Health.Reason != "installation_probe_pending" {
			return status, err
		}
		pending = true
	}
}

func eventuallyStatus(t *testing.T, query hostclient.Query, predicate func(protocol.Status) bool) protocol.Status {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var last protocol.Status
	var lastErr error
	for ctx.Err() == nil {
		last, lastErr = hostclient.Observe(ctx, query)
		if lastErr == nil && predicate(last) {
			return last
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	t.Fatalf("host state gate did not arrive: status=%+v err=%v", last, lastErr)
	return protocol.Status{}
}

func runLocalHost(t *testing.T, config Config, clock clockwork.Clock) <-chan error {
	t.Helper()
	return runLocalHostWithStat(t, config, clock, os.Stat)
}

func runLocalHostWithStat(t *testing.T, config Config, clock clockwork.Clock, stat func(string) (os.FileInfo, error)) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { cancel(); hostgate.Receive(t, joined) })
	go func() { defer close(joined); done <- serve(ctx, config, clock, stat) }()
	return done
}

type fixtureProcess struct {
	control  *os.File
	done     chan struct{}
	err      error // Immutable after done closes; only the Wait goroutine writes it.
	once     sync.Once
	closeErr error
}

func (p *fixtureProcess) release() error {
	p.once.Do(func() { p.closeErr = p.control.Close() })
	return p.closeErr
}

func startHostFixture(t *testing.T, config Config) *fixtureProcess {
	t.Helper()
	input, control, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(config.Executable, "--host-fixture-serve")
	cmd.Env, cmd.Dir, cmd.ExtraFiles = config.Environment, config.Directory, []*os.File{input}
	if err = cmd.Start(); err != nil {
		t.Fatal(errors.Join(err, input.Close(), control.Close()))
	}
	process := &fixtureProcess{control: control, done: make(chan struct{})}
	go func() { process.err = cmd.Wait(); close(process.done) }()
	t.Cleanup(func() {
		if closeErr := process.release(); closeErr != nil {
			t.Error(closeErr)
		}
		hostgate.Receive(t, process.done)
	})
	if err = input.Close(); err != nil {
		t.Fatal(err)
	}
	return process
}
