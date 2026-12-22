package foreground

import (
	"context"
	"errors"
	"log"
	"os"
	"syscall"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/installation/login"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

const checkInterval = 500 * time.Millisecond

// A foreground process stays in its original session while paused. The SDK
// joins its CLI owners and releases the identity lease before we can resume.
func run(ctx context.Context, root, profile string, runtime sdk.Runtime) (string, error) {
	defer notification.Start(ctx, root)()
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	// Publish an explicit stop before releasing the SDK identity. A later
	// successful start can then supersede it without racing this owner.
	finish := func(serveErr error, pausing bool) error {
		var stopErr error
		if interrupt.Requested(ctx) {
			stopErr = foregroundstop.Record(root, profile)
		}
		return errors.Join(stopErr, closeRuntime(runtime, serveErr, pausing))
	}
	served := make(chan error, 1)
	go func() { served <- runtime.Serve(lifetime) }()
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-served:
			return "", finish(err, false)
		case <-ctx.Done():
			cancel()
			return "", finish(<-served, false)
		case <-ticker.C:
			state, err := activation.Read()
			if err != nil {
				cancel()
				return "", errors.Join(err, finish(<-served, false))
			}
			if change := state.ForRoot(root); change.Paused() {
				// Capture the owner before releasing the identity. Reading
				// the current operation after exec could pick a later upgrade.
				cancel()
				return change.Operation, finish(<-served, true)
			}
		}
	}
}

func closeRuntime(runtime sdk.Runtime, serveErr error, pausing bool) error {
	closeErr := runtime.Close()
	if deviceclient.IsExpectedShutdown(serveErr, closeErr) {
		return nil
	}
	// During reconnect backoff the SDK returns both cancellation and the
	// preceding transport failure. Close independently reports cleanup and
	// identity-release faults. Only a coordinated pause may retain this
	// offline process for re-entry. This is not proof of connectivity.
	if pausing && closeErr == nil && interruptedReconnect(serveErr) {
		log.Printf("Gateway offline during upgrade (%v). The connector will retry after resume.", deviceclient.ErrTransport)
		return nil
	}
	return errors.Join(serveErr, closeErr)
}

func interruptedReconnect(err error) bool {
	return errors.Is(err, deviceclient.ErrTransport) && errors.Is(err, context.Canceled) &&
		!errors.Is(err, deviceclient.ErrConfiguration) && !errors.Is(err, deviceclient.ErrPersistence)
}

func awaitSelection(ctx context.Context, c selectedprofile.Profile, local deviceclient.LocalContextInfo) error {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			pending, err := activation.Pending(local.DelegateRoot)
			if err != nil {
				return err
			}
			if pending {
				continue
			}
			target, err := resumeTarget(ctx, c, local)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return err
			}
			if target != "" {
				return reenter(ctx, c, local, target)
			}
		}
	}
}

// Never take an executable path from a control frame. The SDK and activation
// owner must agree after the profile startup lock is released by the upgrader.
func resumeTarget(ctx context.Context, c selectedprofile.Profile, local deviceclient.LocalContextInfo) (string, error) {
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var target string
	err := profilelock.WithProfileLock(check, c.Directory, func() error {
		selected, err := activation.Selected(local.DelegateRoot)
		if err != nil {
			return err
		}
		if selected == "" {
			selected = local.DelegateExecutable
		}
		current, err := c.Client.ProfileMigrationSource(check, c.Directory)
		if err != nil {
			return err
		}
		if current.DelegateRoot != local.DelegateRoot || current.DelegateRootContext != local.DelegateRootContext {
			return deviceclient.ErrConflict
		}
		if current.DelegateExecutable == selected {
			target, err = verifiedexec.LocatePath(selected)
			return err
		}
		if current.DelegateExecutable != local.DelegateExecutable {
			return deviceclient.ErrConflict
		}
		return nil
	})
	return target, err
}

func reenter(ctx context.Context, c selectedprofile.Profile, local deviceclient.LocalContextInfo, target string) error {
	args, restartErr := login.Reentry(ctx, input.ServeArgs(local.DelegateRoot, c.Directory, c.HandoffOperation))
	if restartErr != nil {
		return restartErr
	}
	return syscall.Exec(target, append([]string{target}, args...), os.Environ())
}
