//go:build darwin

package darwinmarker

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procargs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

const readAttempts = 3

func Observe(ctx context.Context, pid int, expectedStartToken, identifier string, strict bool, inspectIdentity func(int) (bool, bool, string, error)) (bool, error) {
	return observe(
		ctx,
		pid,
		expectedStartToken,
		identifier,
		strict,
		func(pid int) ([]byte, error) {
			return unix.SysctlRaw("kern.procargs2", pid)
		},
		inspectIdentity,
		scopepoll.Sleep,
	)
}

func observe(
	ctx context.Context,
	pid int,
	expectedStartToken string,
	identifier string,
	strict bool,
	readProcargs func(int) ([]byte, error),
	inspectIdentity func(int) (bool, bool, string, error),
	waitRetry scopepoll.Sleeper,
) (bool, error) {
	expected := scopeenv.Key + "=" + identifier
	retrying := false
	for attempt := 0; attempt < readAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		data, err := readProcargs(pid)
		if err == nil {
			return parse(pid, expectedStartToken, expected, retrying, data, inspectIdentity)
		}
		if !retryable(err) {
			return classify(pid, err, strict)
		}
		retrying = true
		matches, matchErr := sameProcess(pid, expectedStartToken, inspectIdentity)
		if matchErr != nil || !matches {
			return false, matchErr
		}
		if attempt == readAttempts-1 {
			return classify(pid, err, strict)
		}
		if err = waitRetry(ctx, scopepoll.Interval); err != nil {
			return false, err
		}
	}
	return false, errors.New("darwin process marker read exhausted without a result")
}

func parse(
	pid int,
	expectedStartToken string,
	expected string,
	retrying bool,
	data []byte,
	inspectIdentity func(int) (bool, bool, string, error),
) (bool, error) {
	if retrying {
		matches, err := sameProcess(pid, expectedStartToken, inspectIdentity)
		if err != nil || !matches {
			return false, err
		}
	}
	if !bytes.Contains(data, []byte(expected)) {
		return false, nil
	}
	marked, err := procargs.Contains(data, expected)
	if err != nil {
		return false, fmt.Errorf("parse Darwin environment for PID %d: %w", pid, err)
	}
	return marked, nil
}

func retryable(err error) bool {
	return errors.Is(err, unix.EIO) || errors.Is(err, unix.EINVAL)
}

func sameProcess(
	pid int,
	expectedStartToken string,
	inspectIdentity func(int) (bool, bool, string, error),
) (bool, error) {
	present, zombie, startToken, err := inspectIdentity(pid)
	if err != nil {
		return false, fmt.Errorf("reinspect Darwin identity for PID %d: %w", pid, err)
	}
	return present && !zombie && incarnation.Matches(startToken, expectedStartToken), nil
}

func classify(pid int, err error, strict bool) (bool, error) {
	if errors.Is(err, unix.ESRCH) {
		return false, nil
	}
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.EIO) || errors.Is(err, unix.EINVAL) {
		if strict {
			return false, fmt.Errorf("%w: inspect Darwin environment for PID %d: %w", scopeerr.ErrUnverifiableLaunch, pid, err)
		}
		// Cooperative recovery still owns exact launch identities and connected
		// topology when Darwin omits or cannot copy an unrelated process's
		// environment. Marker discovery is supplemental after a launch. Before a
		// launch, strict pending-start proof continues to fail closed.
		return false, nil
	}
	return false, fmt.Errorf("inspect Darwin environment for PID %d: %w", pid, err)
}
