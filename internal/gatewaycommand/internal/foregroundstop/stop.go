// Package foregroundstop retains an explicit foreground stop during handoff.
// The coordinator holds the installation lock while waiting for the connector,
// so an exiting connector must never acquire that lock or rewrite its plan.
package foregroundstop

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

// Markers are scoped to one operation, root and profile. An offer can
// outlive multiple foreground sessions while the user considers it.
func marker(root, profile string) (string, error) {
	state, err := activation.Read()
	if err != nil {
		return "", err
	}
	change := state.ForRoot(root)
	if change == nil {
		return "", nil
	}
	return operationMarker(change.Operation, root, profile)
}

func operationMarker(operation, root, profile string) (string, error) {
	dir, err := activation.Directory()
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(operation + "\x00" + root + "\x00" + profile))
	return filepath.Join(dir, fmt.Sprintf("gateway-stop-%x", key)), nil
}

// CheckLogin fences delayed session jobs. A stopped profile cannot be
// rearmed by replaying a submission, even if the launch was previously valid.
func CheckLogin(root, profile, operation string) error {
	state, err := activation.Read()
	if err != nil {
		return err
	}
	change := state.ForRoot(root)
	if !change.Restarting() || change.Operation != operation {
		return activation.ErrConflict
	}
	return CheckStop(root, profile, operation)
}

// CheckStop names the requested operation even if the coordinator has
// already observed the SDK lease and finished while OpenRuntime returned.
func CheckStop(root, profile, operation string) error {
	path, err := operationMarker(operation, root, profile)
	if err != nil {
		return err
	}
	stopped, err := present(path)
	if stopped {
		return activation.ErrConflict
	}
	return err
}

// Interrupted covers Ctrl-C on both sides of exec while no runtime is owned.
// A failed ordinary command never inherits the handoff's stop authority.
func Interrupted(ctx context.Context, c selectedprofile.Profile, expectedRoot string) error {
	if c.HandoffOperation == "" || !interrupt.Requested(ctx) {
		return nil
	}
	// Keep cleanup bounded independently of the canceled startup. Only
	// local validation and publication are allowed under this context.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return profilelock.WithProfileLock(cleanup, c.Directory, func() error {
		// Interruption may have prevented the original profile read.
		source, err := c.Client.ProfileMigrationSource(cleanup, c.Directory)
		if err != nil {
			return err
		}
		if expectedRoot != "" && source.DelegateRoot != expectedRoot {
			return deviceclient.ErrConflict
		}
		return recordIfIdle(cleanup, source.DelegateRoot, c.Directory, c.HandoffOperation)
	})
}

// The profile lock serializes the stop with other connector starts.
func recordIfIdle(ctx context.Context, root, profile, operation string) error {
	state, err := activation.Read()
	if err != nil {
		return err
	}
	change := state.ForRoot(root)
	if change == nil || change.Operation != operation {
		return nil
	}
	held, err := connectorlease.Held(ctx, profile)
	if err != nil || held {
		return err
	}
	return record(operationMarker(operation, root, profile))
}

func Record(root, profile string) error {
	return record(marker(root, profile))
}

func record(path string, err error) error {
	if err != nil || path == "" {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		if err = errors.Join(diskbarrier.BarrierFile(file), file.Close()); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	return verify(path, info)
}

func Requested(root, profile string) (bool, error) {
	path, err := marker(root, profile)
	if err != nil || path == "" {
		return false, err
	}
	return present(path)
}

// Started is called only after acquiring the SDK runtime under the profile
// lock. Failed or competing starts never supersede the previous owner's stop.
func Started(root, profile string) error {
	path, err := marker(root, profile)
	if err != nil || path == "" {
		return err
	}
	found, err := present(path)
	if err != nil || !found {
		return err
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	return diskbarrier.Directory(filepath.Dir(path))
}

func present(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = verify(path, info)
	return err == nil, err
}

func verify(path string, info os.FileInfo) error {
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() || !info.Mode().IsRegular() || owner.Nlink != 1 || info.Size() != 0 || info.Mode().Perm()&0o077 != 0 {
		return activation.ErrInvalid
	}
	return diskbarrier.Directory(filepath.Dir(path))
}
