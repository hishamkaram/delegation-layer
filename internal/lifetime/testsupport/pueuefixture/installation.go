//go:build linux || darwin

package pueuefixture

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func shutdownLeaseBinaryPath(candidate string) (string, error) {
	if !filepath.IsAbs(candidate) {
		return "", errors.New("DELEGATE_SHUTDOWN_LEASE_PUEUE must name an absolute native fixture")
	}
	path, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", errors.New("native Pueue fixture must be an executable regular file")
	}
	return path, nil
}

func Verify(ctx context.Context, runShutdownLeaseCommand func(context.Context, *exec.Cmd) ([]byte, error)) (string, error) {
	path, err := shutdownLeaseBinaryPath(os.Getenv("DELEGATE_SHUTDOWN_LEASE_PUEUE"))
	if err != nil {
		return "", err
	}
	versionCtx, cancel := context.WithTimeout(ctx, hanglimit.Duration)
	defer cancel()
	command := exec.Command(path, "--version")
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	output, err := runShutdownLeaseCommand(versionCtx, command)
	if err != nil {
		return "", err
	}
	if string(output) != "pueue 4.0.4\n" {
		return "", errors.New("native fixture did not report exact pinned Pueue 4.0.4")
	}
	return path, nil
}
