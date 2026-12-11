package guisession

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
)

// Launcher submits and withdraws one-shot jobs in the user's GUI login domain.
type Launcher interface {
	// Available succeeds only when the gui/<uid> domain exists.
	Available(ctx context.Context) error
	Submit(ctx context.Context, label, plistPath string) error
	// Remove withdraws the exact job label; an absent label is success.
	Remove(ctx context.Context, label string) error
}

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
	err := execution.RunIsolatedCommandNullOutput(ctx, l.owner, command)
	if code, exited := execution.NativeCommandExitCode(err); exited {
		return code, nil
	}
	return -1, err
}

// renderJob describes the one-shot helper: it runs once at load, is never
// restarted, and launchd leaves the owner it starts running after it exits.
// No SessionCreate key: the job joins the existing GUI security session.
func renderJob(label, runner, requestDir string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\"><dict><key>Label</key>")
	err := writeXMLString(&b, label)
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, argument := range []string{runner, HelperMode, requestDir} {
		err = errors.Join(err, writeXMLString(&b, argument))
	}
	b.WriteString("</array><key>WorkingDirectory</key><string>/</string>")
	b.WriteString("<key>RunAtLoad</key><true/><key>KeepAlive</key><false/><key>AbandonProcessGroup</key><true/>")
	b.WriteString("<key>StandardInPath</key><string>/dev/null</string><key>StandardOutPath</key><string>/dev/null</string><key>StandardErrorPath</key><string>/dev/null</string></dict></plist>\n")
	return b.Bytes(), err
}

func writeXMLString(b *bytes.Buffer, value string) error {
	b.WriteString("<string>")
	err := xml.EscapeText(b, []byte(value))
	b.WriteString("</string>")
	return err
}
