//go:build linux

package lifetime

import (
	"context"
	"fmt"
	"syscall"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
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
	// Despite its historical name, this primitive opens verified pidfds and
	// signals only these exact identities. Never enumerate/broadcast the group.
	return signalVerifiedProcessGroup(ctx, nil, group, []launchidentity.LaunchRef{launch}, signal)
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
	return signalVerifiedProcessGroup(ctx, nil, group, []launchidentity.LaunchRef{launch}, signal)
}
