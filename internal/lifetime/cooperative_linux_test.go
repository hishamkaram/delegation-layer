//go:build linux

package lifetime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pidfixture"
	"golang.org/x/sys/unix"
)

const (
	linuxOrphanHelperMode = "DELEGATE_LINUX_ORPHAN_HELPER"
	linuxOrphanPIDFile    = "DELEGATE_LINUX_ORPHAN_PID_FILE"
)

func TestLinuxProcessScopeTerminatesReparentedMarkedSession(t *testing.T) {
	if runLinuxOrphanHelperMode(t) {
		return
	}
	fixture := startLinuxOrphanFixture(t)
	assertLinuxOrphanRetainedAndTerminated(t, fixture)
}

func TestLinuxProcessScopeReapsAdoptedZombie(t *testing.T) {
	if runLinuxOrphanHelperMode(t) {
		return
	}
	pidFile := filepath.Join(t.TempDir(), "zombie.pid")
	ref := testProcessGroupRef(t)
	scope, err := Open(ref)
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := scope.Release(); releaseErr != nil {
			t.Errorf("scope Release: %v", releaseErr)
		}
	})

	cmd := exec.Command(os.Args[0], "-test.run=^TestLinuxProcessScopeReapsAdoptedZombie$")
	cmd.Env = append(os.Environ(), linuxOrphanHelperMode+"=zombie-root", linuxOrphanPIDFile+"="+pidFile)
	if err = scope.Configure(cmd); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	rootRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	childPID := pidfixture.Wait(t, pidFile)
	if err = cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	waitForLinuxWaitableZombie(t, childPID)
	empty, err := scope.Empty([]launchidentity.LaunchRef{rootRef})
	if err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("scope remained populated after reaping its adopted zombie")
	}
	present, _, _, err := procfs.Inspect(childPID)
	if err != nil {
		t.Fatal(err)
	}
	if present {
		t.Fatalf("adopted zombie PID %d remained present", childPID)
	}
}

type linuxOrphanFixture struct {
	scope    *Scope
	rootRef  launchidentity.LaunchRef
	childRef launchidentity.LaunchRef
	childPID int
	rootCmd  *exec.Cmd
}

func startLinuxOrphanFixture(t *testing.T) linuxOrphanFixture {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "orphan.pid")
	ref := testProcessGroupRef(t)
	scope, err := Open(ref)
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := scope.Release(); releaseErr != nil {
			t.Errorf("scope Release: %v", releaseErr)
		}
	})
	fixture := &linuxOrphanFixture{scope: scope}
	t.Cleanup(func() { cleanupLinuxOrphanFixture(t, *fixture) })

	cmd := exec.Command(os.Args[0], "-test.run=^TestLinuxProcessScopeTerminatesReparentedMarkedSession$")
	cmd.Env = append(os.Environ(), linuxOrphanHelperMode+"=root", linuxOrphanPIDFile+"="+pidFile)
	if err = scope.Configure(cmd); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fixture.rootCmd = cmd
	rootRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Logf("failed root helper exited with: %v", waitErr)
		}
		t.Fatal(err)
	}
	fixture.rootRef = rootRef
	childPID := pidfixture.Wait(t, pidFile)
	childPresent, childToken, err := hostprocess.Started(childPID)
	if err != nil || !childPresent {
		t.Fatalf("observe orphan child PID %d: present=%t err=%v", childPID, childPresent, err)
	}
	childPGID, err := processGroupID(childPID)
	if err != nil {
		t.Fatal(err)
	}
	childRef, err := launchidentity.NewLaunchRef(childPID, childToken, childPGID)
	if err != nil {
		t.Fatal(err)
	}
	fixture.childRef = childRef
	fixture.childPID = childPID
	return *fixture
}

func assertLinuxOrphanRetainedAndTerminated(t *testing.T, fixture linuxOrphanFixture) {
	t.Helper()
	if waitErr := fixture.rootCmd.Wait(); waitErr != nil {
		t.Fatalf("orphan root helper: %v", waitErr)
	}
	rootPresent, _, err := hostprocess.Live(fixture.rootRef.PID())
	if err != nil {
		t.Fatal(err)
	}
	if rootPresent {
		t.Fatalf("root PID %d remained present after Wait", fixture.rootRef.PID())
	}
	empty, err := fixture.scope.Empty([]launchidentity.LaunchRef{fixture.rootRef})
	if err != nil {
		t.Fatal(err)
	}
	if empty {
		t.Fatal("marked reparented child was not retained by the Linux process scope")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err = fixture.scope.Terminate(ctx, []launchidentity.LaunchRef{fixture.rootRef}); err != nil {
		t.Fatal(err)
	}
	childAlive, _, err := hostprocess.Live(fixture.childPID)
	if err != nil {
		t.Fatal(err)
	}
	if childAlive {
		t.Fatalf("marked orphan child PID %d survived Linux scope termination", fixture.childPID)
	}
}

func cleanupLinuxOrphanFixture(t *testing.T, fixture linuxOrphanFixture) {
	t.Helper()
	refs := make([]launchidentity.LaunchRef, 0, 2)
	if fixture.rootRef.PID() > 0 {
		refs = append(refs, fixture.rootRef)
	}
	if fixture.childRef.PID() > 0 {
		refs = append(refs, fixture.childRef)
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if len(refs) > 0 {
		if err := fixture.scope.Terminate(cleanupCtx, refs); err != nil {
			t.Logf("cleanup orphan scope: %v", err)
			for _, ref := range refs {
				killVerifiedLinuxTestProcess(t, ref)
			}
		}
	} else if fixture.rootCmd != nil && fixture.rootCmd.Process != nil && fixture.rootCmd.ProcessState == nil {
		if err := fixture.scope.Terminate(cleanupCtx, nil); err != nil {
			t.Logf("cleanup root helper scope: %v", err)
		}
	}
	if fixture.rootCmd != nil && fixture.rootCmd.Process != nil && fixture.rootCmd.ProcessState == nil {
		if err := fixture.rootCmd.Wait(); err != nil {
			t.Logf("wait root helper during cleanup: %v", err)
		}
	}
}

func runLinuxOrphanHelperMode(t *testing.T) bool {
	t.Helper()
	switch os.Getenv(linuxOrphanHelperMode) {
	case "root":
		runLinuxOrphanRootHelper(t)
		return true
	case "child":
		for {
			time.Sleep(time.Hour)
		}
	case "zombie-root":
		runLinuxZombieRootHelper(t)
		return true
	case "zombie-child":
		return true
	default:
		return false
	}
}

func killVerifiedLinuxTestProcess(t *testing.T, ref launchidentity.LaunchRef) {
	t.Helper()
	operations := nativeLinuxPidfdOperations()
	handle, present, err := openVerifiedLinuxProcessHandle(ref.PGID(), ref, operations)
	if err != nil {
		t.Errorf("open verified cleanup PID %d: %v", ref.PID(), err)
		return
	}
	if !present {
		return
	}
	defer func() {
		if closeErr := operations.close(handle.fd); closeErr != nil {
			t.Errorf("close cleanup pidfd: %v", closeErr)
		}
	}()
	if err = unix.PidfdSendSignal(handle.fd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		t.Errorf("kill verified cleanup PID %d: %v", ref.PID(), err)
	}
}

func runLinuxZombieRootHelper(t *testing.T) {
	pidFile := os.Getenv(linuxOrphanPIDFile)
	if pidFile == "" {
		t.Fatal("zombie PID file is empty")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestLinuxProcessScopeReapsAdoptedZombie$")
	child.Env = append(os.Environ(), linuxOrphanHelperMode+"=zombie-child")
	if err := configureProcessGroupCommand(nil, child); err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := pidfixture.Publish(pidFile, child.Process.Pid); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxPidfdVerificationRejectsProcessReusedAfterHandleOpen(t *testing.T) {
	ref, err := launchidentity.NewLaunchRef(4242, "linux:old", 4242)
	if err != nil {
		t.Fatal(err)
	}
	closed := 0
	handles, err := openVerifiedLinuxProcessHandles(4242, []launchidentity.LaunchRef{ref}, linuxPidfdOperations{
		open: func(pid int) (int, error) {
			if pid != ref.PID() {
				t.Fatalf("opened PID %d, want %d", pid, ref.PID())
			}
			return 9, nil
		},
		inspect: func(pid int) (procstat.Record, bool, error) {
			return procstat.Record{PID: pid, PGID: ref.PGID(), SessionID: ref.PGID(), StartToken: "linux:reused"}, true, nil
		},
		close: func(fd int) error {
			if fd != 9 {
				t.Fatalf("closed pidfd %d, want 9", fd)
			}
			closed++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(handles) != 0 || closed != 1 {
		t.Fatalf("reused PID retained handles=%+v closed=%d", handles, closed)
	}
}

func runLinuxOrphanRootHelper(t *testing.T) {
	pidFile := os.Getenv(linuxOrphanPIDFile)
	if pidFile == "" {
		t.Fatal("orphan PID file is empty")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestLinuxProcessScopeTerminatesReparentedMarkedSession$")
	child.Env = append(os.Environ(), linuxOrphanHelperMode+"=child")
	if err := configureProcessGroupCommand(nil, child); err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := pidfixture.Publish(pidFile, child.Process.Pid); err != nil {
		t.Fatal(err)
	}
}

func TestProcessGroupObservesStartedZombieBeforeWait(t *testing.T) {
	scope, cmd := commandForProcessGroup(t, "exit 0")
	t.Cleanup(func() {
		if releaseErr := scope.Release(); releaseErr != nil {
			t.Errorf("scope Release: %v", releaseErr)
		}
	})
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			if waitErr := cmd.Wait(); waitErr != nil {
				t.Errorf("cleanup Wait: %v", waitErr)
			}
		}
	})

	waitForZombie(t, cmd.Process.Pid)

	launchRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("ObserveStarted zombie: %v", err)
	}
	if launchRef.PID() != cmd.Process.Pid || launchRef.StartToken() == "" || launchRef.PGID() != cmd.Process.Pid {
		t.Fatalf("ObserveStarted zombie returned %#v", launchRef)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	waited = true
}

func waitForZombie(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			t.Fatalf("read child stat: %v", err)
		}
		closing := strings.LastIndex(string(data), ")")
		if closing >= 0 {
			fields := strings.Fields(string(data)[closing+1:])
			if len(fields) > 0 && fields[0] == "Z" {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not become a zombie before Wait")
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForLinuxWaitableZombie(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var info unix.Siginfo
		if err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil); err != nil {
			t.Fatalf("observe waitable adopted child %d: %v", pid, err)
		}
		if info.Signo == int32(unix.SIGCHLD) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("adopted child did not become waitable before scope reaping")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLinuxProcessStatThreadGroupLiveness(t *testing.T) {
	tests := []struct {
		name    string
		state   string
		threads string
		zombie  bool
		invalid bool
	}{
		{name: "released zombie", state: "Z", threads: "0", zombie: true},
		{name: "waitable zombie", state: "Z", threads: "1", zombie: true},
		{name: "live surviving thread", state: "Z", threads: "2"},
		{name: "live leader", state: "S", threads: "1"},
		{name: "negative count", state: "Z", threads: "-1", invalid: true},
		{name: "noncanonical count", state: "Z", threads: "02", invalid: true},
		{name: "invalid count", state: "S", threads: "bad", invalid: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fields := make([]string, 20)
			for i := range fields {
				fields[i] = "0"
			}
			fields[0], fields[1], fields[2], fields[3] = test.state, "41", "42", "43"
			fields[17], fields[19] = test.threads, "12345"
			data := []byte("44 (worker) " + strings.Join(fields, " "))
			record, err := procstat.Parse(data)
			if (err != nil) != test.invalid {
				t.Fatalf("parse error = %v, want invalid %t", err, test.invalid)
			}
			if test.invalid {
				return
			}
			if record.Zombie != test.zombie || linuxCensusSnapshot(record).Zombie != test.zombie {
				t.Fatalf("group zombie verdict = %#v, want %t", record, test.zombie)
			}
			present, token, err := procstat.Live(procstat.Identity(data))
			if err != nil || present == test.zombie || (present && token != "linux:12345") {
				t.Fatalf("identity present=%t token=%q err=%v", present, token, err)
			}
		})
	}
}
