//go:build darwin

package lifetime

import (
	"context"
	"fmt"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/audittoken"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func SignalHostFixture(ctx context.Context, process processidentity.ProcessRef, signal syscall.Signal) error {
	if signal != syscall.SIGINT && signal != syscall.SIGTERM && signal != syscall.SIGHUP {
		return fmt.Errorf("unsupported native scheduler acceptance signal %d", signal)
	}
	group, err := processGroupID(process.PID())
	if err != nil {
		return err
	}
	if group != process.PID() {
		return fmt.Errorf("native test host has no invocation-owned independent session")
	}
	launch, err := launchidentity.NewLaunchRef(process.PID(), process.StartToken(), group)
	if err != nil {
		return err
	}
	observe := darwinproc.Reader(darwinproc.Native).Info
	if signal == syscall.SIGTERM {
		present, signalErr := signalDarwinProcessWith(ctx, launch, signal, observe, signalDarwinProcess)
		if signalErr == nil && !present {
			signalErr = scopeerr.ErrUnverifiableLaunch
		}
		return signalErr
	}
	// The production guardian deliberately permits only TERM/KILL. For this
	// test's INT/HUP use its exact identity check and native audit-token ABI,
	// keeping that production guard unchanged and never signalling a PGID.
	present, _, err := signalDarwinProcessOnce(ctx, launch, signal, observe, nativeSchedulerHostAuditSignal)
	if err == nil && !present {
		return scopeerr.ErrUnverifiableLaunch
	}
	return err
}

func nativeSchedulerHostAuditSignal(pid int, version int32, signal syscall.Signal) error {
	if signal != syscall.SIGINT && signal != syscall.SIGHUP {
		return fmt.Errorf("unsupported audit-token acceptance signal %d", signal)
	}
	token, err := audittoken.Encode(pid, version)
	if err != nil {
		return err
	}
	returned, err := darwinproc.Native(darwinProcInfoCallSignalAuditToken, 0, uint32(signal), 0, token)
	if err != nil {
		return err
	}
	if returned != 0 {
		return fmt.Errorf("%w: audit-token signal returned %d", scopeerr.ErrUnverifiableLaunch, returned)
	}
	return nil
}

func KillLeaseFixture(ctx context.Context, ref processidentity.ProcessRef) error {
	signal := syscall.SIGKILL
	group, err := processGroupID(ref.PID())
	if err != nil {
		return err
	}
	launch, err := launchidentity.NewLaunchRef(ref.PID(), ref.StartToken(), group)
	if err != nil {
		return err
	}
	present, err := signalDarwinProcessWith(ctx, launch, signal, darwinproc.Reader(darwinproc.Native).Info, signalDarwinProcess)
	if err == nil && !present {
		return errProcessNoSuchEntity
	}
	return err
}
