// Package sessionjob submits a one-shot user job to the platform's login
// manager. Submission never implies that an installation was successful.
package sessionjob

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchctl"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
)

func Agent(label string, argv []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<plist version="1.0"><dict><key>Label</key><string>`)
	if err := xml.EscapeText(&b, []byte(label)); err != nil {
		return nil, err
	}
	b.WriteString(`</string><key>ProgramArguments</key><array>`)
	for _, arg := range argv {
		b.WriteString("<string>")
		if err := xml.EscapeText(&b, []byte(arg)); err != nil {
			return nil, err
		}
		b.WriteString("</string>")
	}
	b.WriteString(`</array><key>RunAtLoad</key><true/><key>KeepAlive</key><false/><key>LaunchOnlyOnce</key><true/><key>LimitLoadToSessionType</key><string>Aqua</string></dict></plist>`)
	return b.Bytes(), nil
}

func Start(ctx context.Context, runner string, argv []string) (result error) {
	// An npm package launcher has an env-node shebang. The manager does not
	// inherit an interactive shell's PATH, so resolve the installed interpreter
	// once, without persisting the rest of the caller's environment.
	if len(argv) > 0 && filepath.Base(argv[0]) == "launch.mjs" {
		node, err := pathsearch.LookPath("node", os.Environ())
		if err != nil {
			return err
		}
		argv = append([]string{node}, argv...)
	}
	return start(ctx, runner, argv, false)
}

func StartSession(ctx context.Context, runner string, argv []string) error {
	return start(ctx, runner, argv, true)
}

func start(ctx context.Context, runner string, argv []string, host bool) (result error) {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) || !filepath.IsAbs(runner) {
		return os.ErrInvalid
	}
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	label := "org.delegation-layer.activation." + id
	if runtime.GOOS == "linux" {
		flags := []string{"--user", "--collect", "--property=Type=exec", "--expand-environment=no", "--unit=" + label}
		if host {
			flags = append(flags, "--property=PartOf=graphical-session.target", "--property=Requisite=graphical-session.target", "--property=After=graphical-session.target", "--property=KillMode=process", "--property=SendSIGKILL=no", "--property=TimeoutStopSec=infinity")
		}
		command := exec.Command("/usr/bin/systemd-run", append(append(flags, "--"), argv...)...)
		command.Dir = "/"
		bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return isolatedcmd.RunNullOutput(bounded, runner, command)
	}
	if runtime.GOOS != "darwin" {
		return errors.ErrUnsupported
	}
	data, err := Agent(label, argv)
	if err != nil {
		return err
	}
	dir, err := os.OpenRoot(os.TempDir())
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	f, stage, err := staged.Create(dir, label+".plist")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, stage.Cleanup()) }()
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	path, err := stage.Path()
	if err != nil {
		return err
	}
	return launchctl.NewNativeLauncher(runner, os.Geteuid()).Submit(ctx, label, path)
}
