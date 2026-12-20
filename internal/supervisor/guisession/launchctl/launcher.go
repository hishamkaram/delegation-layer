package launchctl

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"time"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	commandreceipt "github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
)

const (
	launchctlPath = "/bin/launchctl"
	// launchctl bootout of an unloaded label exits 3 (observed on macOS 26/27;
	// launchctl documents no exit-code taxonomy, so only 0 and 3 count).
	launchctlBootoutAbsent = 3
	launchctlTimeout       = 10 * time.Second
)

// NativeLauncher runs launchctl through Delegate's isolated native command
// owner, the installed delegate-run executable.
type NativeLauncher struct {
	owner string
	uid   int
}

func NewNativeLauncher(owner string, uid int) NativeLauncher {
	return NativeLauncher{owner: owner, uid: uid}
}

func (l NativeLauncher) domain() string { return "gui/" + strconv.Itoa(l.uid) }

func (l NativeLauncher) Available(ctx context.Context) error {
	code, err := l.run(ctx, "print", l.domain())
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("GUI login domain is unavailable (launchctl exit %d)", code)
	}
	return nil
}

func (l NativeLauncher) Submit(ctx context.Context, label, plistPath string) error {
	code, err := l.run(ctx, "bootstrap", l.domain(), plistPath)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("GUI session job %s was not submitted (launchctl exit %d)", label, code)
	}
	return nil
}

func (l NativeLauncher) Remove(ctx context.Context, label string) error {
	code, err := l.run(ctx, "bootout", l.domain()+"/"+label)
	if err != nil {
		return err
	}
	if code != 0 && code != launchctlBootoutAbsent {
		return fmt.Errorf("GUI session job %s was not withdrawn (launchctl exit %d)", label, code)
	}
	return nil
}

func (l NativeLauncher) run(parent context.Context, args ...string) (int, error) {
	if l.owner == "" || l.uid < 0 {
		return -1, errors.New("GUI session launcher is not configured")
	}
	ctx, cancel := context.WithTimeout(parent, launchctlTimeout)
	defer cancel()
	command := exec.Command(launchctlPath, args...)
	command.Dir = "/"
	command.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	// launchctl output is not an API and may echo inherited values; discard it.
	err := isolatedcmd.RunNullOutput(ctx, l.owner, command)
	if code, exited := commandreceipt.ExitCode(err); exited {
		return code, nil
	}
	return -1, err
}
