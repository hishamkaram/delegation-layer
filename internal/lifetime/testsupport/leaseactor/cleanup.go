//go:build linux || darwin

package leaseactor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasewire"
)

func shutdownLeaseCleanupFixture(ctx context.Context, directory, mode string) error {
	signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ref, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return err
	}
	if mode == "driver-retained" {
		inner := os.Getenv("DELEGATE_SHUTDOWN_LEASE_RETAIN_DIRECTORY")
		if !filepath.IsAbs(inner) {
			return errors.New("retained cleanup fixture requires original parent-owned directory")
		}
		if err = fixturerecord.Publish(filepath.Join(inner, "fixture-member"), false, func(writer io.Writer) error {
			_, writeErr := io.WriteString(writer, "owned native fixture\n")
			return writeErr
		}); err != nil {
			return err
		}
		identity := leasewire.Identity{PID: ref.PID(), Token: ref.StartToken()}
		record := leasewire.DriverRecord{Directory: inner, Owner: identity, CLI: identity}
		if err = fixturerecord.Publish(filepath.Join(directory, "ready.json"), false, func(writer io.Writer) error { return json.NewEncoder(writer).Encode(record) }); err != nil {
			return err
		}
	}
	if err = leasewire.WriteIdentity(directory, "entered", ref); err != nil {
		return err
	}
	<-signalCtx.Done()
	return fixturerecord.Publish(filepath.Join(directory, "driver.closed"), false, func(writer io.Writer) error {
		_, writeErr := io.WriteString(writer, "cooperative cleanup ran\n")
		return writeErr
	})
}
