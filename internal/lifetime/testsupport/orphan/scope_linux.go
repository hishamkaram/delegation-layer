//go:build linux

package orphan

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pidfixture"
	"golang.org/x/sys/unix"
)

const (
	linuxMode    = "DELEGATE_LINUX_ORPHAN_HELPER"
	linuxPIDFile = "DELEGATE_LINUX_ORPHAN_PID_FILE"
	sessionCase  = "-test.run=^TestLinuxProcessScopeTerminatesReparentedMarkedSession$"
	zombieCase   = "-test.run=^TestLinuxProcessScopeReapsAdoptedZombie$"
	// LinuxBackstop is a last resort. The outer scope must terminate and
	// prove the child absent strictly before this can expire.
	LinuxBackstop = 30 * time.Second
)

// LinuxSession and LinuxZombie prepare fixed intermediary parents. The
// original subreaper configures the scope, supplies the private pipe and
// owns the sole Wait on the intermediary.
func LinuxSession(t *testing.T, path string) *exec.Cmd {
	return linuxCommand(t, path, sessionCase, "root")
}

func LinuxZombie(t *testing.T, path string) *exec.Cmd {
	return linuxCommand(t, path, zombieCase, "zombie-root")
}

func linuxCommand(t *testing.T, path, test, role string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, test)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), linuxMode+"="+role, linuxPIDFile+"="+path)
	return cmd
}

func LinuxHelper(t *testing.T) bool {
	t.Helper()
	switch os.Getenv(linuxMode) {
	case "root":
		runLinuxParent(t, sessionCase, "child")
	case "zombie-root":
		runLinuxParent(t, zombieCase, "zombie-child")
	case "child":
		time.Sleep(LinuxBackstop)
		t.Fatal("orphan reached its backstop without scope termination")
	case "zombie-child":
		// Exit immediately. Only the adopting subreaper may consume this exit.
	default:
		return false
	}
	return true
}

func runLinuxParent(t *testing.T, test, role string) {
	t.Helper()
	path := os.Getenv(linuxPIDFile)
	if path == "" {
		t.Fatal("missing orphan PID path")
	}
	// ExtraFiles[0] belongs to this intermediary. Never pass it to the
	// descendant, even if the public PID cannot be published.
	const fd = 3
	unix.CloseOnExec(fd)
	status := os.NewFile(fd, "orphan identity")
	if status == nil {
		t.Fatal("missing orphan identity channel")
	}
	info, err := status.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal(errors.Join(errors.New("expected an orphan identity pipe"), err, status.Close()))
	}
	pid, startErr := start([]string{test}, []string{linuxMode + "=" + role}, nil, nil)
	if pid == 0 {
		t.Fatal(errors.Join(startErr, status.Close()))
	}
	_, sendErr := fmt.Fprintln(status, pid)
	if err = errors.Join(startErr, sendErr, status.Close(), pidfixture.Publish(path, pid)); err != nil {
		t.Fatal(err)
	}
}
