package selector

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/hishamkaram/delegation-layer/internal/execution/isolated"
)

var ErrProbe = errors.New("installed release did not pass native role checks")

// Probe uses the bundled command owner for each native role. No installed
// binary is copied or read. Version equality alone cannot prove readiness.
func Probe(ctx context.Context, dir string) (string, error) {
	return (Layout{Previous: dir}).Probe(ctx)
}

func (l Layout) Probe(ctx context.Context) (string, error) {
	if err := l.verify(); err != nil {
		return "", err
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	version, err := l.identify(bounded, "delegate", "version")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	if semver.Canonical(version) != version {
		return "", ErrProbe
	}
	client, err := l.identify(bounded, "pueue", "--version")
	if err != nil {
		return "", err
	}
	daemon, err := l.identify(bounded, "pueued", "--version")
	if err != nil || daemon != client {
		return "", errors.Join(ErrProbe, err)
	}
	return strings.TrimPrefix(version, "v"), nil
}

func (l Layout) identify(ctx context.Context, role, arg string) (string, error) {
	cmd := exec.Command(l.rolePath(role), arg)
	cmd.Dir = l.Previous
	var output versionOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	if err := isolated.Run(ctx, filepath.Join(l.Previous, "delegate-run"), cmd); err != nil {
		return "", errors.Join(ErrProbe, err)
	}
	fields := strings.Fields(output.String())
	if len(fields) != 2 || fields[0] != role {
		return "", ErrProbe
	}
	return fields[1], nil
}

type versionOutput struct{ text strings.Builder }

func (v *versionOutput) String() string { return v.text.String() }
func (v *versionOutput) Write(p []byte) (int, error) {
	if len(p)+v.text.Len() > 1024 {
		return 0, ErrProbe
	}
	return v.text.Write(p)
}
