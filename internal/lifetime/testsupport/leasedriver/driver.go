//go:build linux || darwin

package leasedriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasechild"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasewire"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

type Host struct {
	Kill   leasechild.Kill
	Signal func(context.Context, processidentity.ProcessRef, syscall.Signal) error
}

type shutdownLeaseDriverProbe struct {
	host      Host
	directory *fixturepath.Directory
	child     *leasechild.Child
	output    bytes.Buffer
}

func (host Host) Interrupt(t *testing.T) {
	if os.Getenv("DELEGATE_SHUTDOWN_LEASE_PROOF") != "1" {
		t.Skip("explicit native C3 driver interruption proof")
	}
	probe := &shutdownLeaseDriverProbe{host: host}
	t.Cleanup(func() { probe.cleanup(t) })
	var err error
	probe.directory, err = fixturepath.New()
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestShutdownLeaseNativeProof$/^shutdown$", hanglimit.ChildTimeout, "-test.v")
	command.Env = append(raceenv.Prepare(os.Environ()), "DELEGATE_SHUTDOWN_LEASE_DRIVER_GATE="+probe.directory.Path())
	command.Stdout, command.Stderr = &probe.output, &probe.output
	if err = lifetimesession.ConfigureIndependentSession(command); err != nil {
		t.Fatal(err)
	}
	probe.child, err = host.Kill.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = leasewire.WaitFile(ctx, probe.directory.Path(), "ready.json"); err != nil {
		t.Fatal(err)
	}
	if err = host.Signal(ctx, probe.child.Reference(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	waitErr := probe.child.Wait(ctx)
	var exited *exec.ExitError
	if !errors.As(waitErr, &exited) || exited.ExitCode() != 1 {
		t.Fatalf("interrupted proof driver must fail normally after cleanup: %v\n%s", waitErr, probe.closedOutput())
	}
	record, err := probe.observation()
	if err != nil {
		t.Fatal(err)
	}
	for _, identity := range []leasewire.Identity{record.Owner, record.CLI} {
		ref, refErr := processidentity.NewProcessRef(identity.PID, identity.Token)
		if refErr != nil {
			t.Fatal(refErr)
		}
		if err = processwatch.WaitProcessAbsent(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Lstat(record.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted driver retained its native case directory %s: %v", record.Directory, err)
	}
	t.Log("real SIGINT canceled exact independent driver; its pinned case and native owner/CLI closed before direct driver Wait")
}

func (p *shutdownLeaseDriverProbe) observation() (leasewire.DriverRecord, error) {
	var record leasewire.DriverRecord
	data, err := p.directory.ReadFile("ready.json")
	if err != nil {
		return record, err
	}
	err = json.Unmarshal(data, &record)
	if err == nil && !filepath.IsAbs(record.Directory) {
		err = errors.New("driver fixture directory is not absolute")
	}
	return record, err
}

func (p *shutdownLeaseDriverProbe) stopDriver(ctx context.Context) error {
	if p.child == nil {
		return nil
	}
	select {
	case <-p.child.Done():
		return nil
	default:
	}
	signalErr := p.host.Signal(ctx, p.child.Reference(), syscall.SIGTERM)
	// One stage of the cleanup: closing the recorded actors needs the rest of ctx.
	cooperativeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	waitErr := p.child.Wait(cooperativeCtx)
	cancel()
	select {
	case <-p.child.Done():
		var exited *exec.ExitError
		if errors.As(waitErr, &exited) {
			waitErr = nil
		}
		return errors.Join(signalErr, waitErr)
	default:
		return errors.Join(signalErr, fmt.Errorf("driver cooperative cleanup did not settle exact Wait: %w", waitErr), leasechild.Finalize(ctx, p.child))
	}
}

func (p *shutdownLeaseDriverProbe) release(ctx context.Context) error {
	closeErr := p.stopDriver(ctx)
	if p.child == nil {
		return closeErr
	}
	record, readErr := p.observation()
	if readErr != nil {
		return errors.Join(closeErr, fmt.Errorf("driver PID=%d ref=%d/%q; actors UNKNOWN; inner directory UNKNOWN: %w", p.child.PID(), p.child.Reference().PID(), p.child.Reference().StartToken(), readErr))
	}
	return errors.Join(closeErr, p.closeRecordedActors(ctx, record), shutdownLeaseRetainedDirectory(record.Directory))
}

func (p *shutdownLeaseDriverProbe) closeRecordedActors(ctx context.Context, record leasewire.DriverRecord) (closeErr error) {
	for _, identity := range []leasewire.Identity{record.Owner, record.CLI} {
		ref, refErr := processidentity.NewProcessRef(identity.PID, identity.Token)
		closeErr = errors.Join(closeErr, refErr)
		if refErr != nil {
			continue
		}
		present, observeErr := processwatch.ProcessPresent(ref)
		closeErr = errors.Join(closeErr, observeErr)
		if present {
			closeErr = errors.Join(closeErr, p.host.Kill(ctx, ref))
		}
		closeErr = errors.Join(closeErr, processwatch.WaitProcessAbsent(ctx, ref))
	}
	return closeErr
}

func shutdownLeaseRetainedDirectory(directory string) error {
	_, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inner directory %s remains unverified and retained: %w", directory, err)
	}
	return fmt.Errorf("inner directory %s retained; cleanup has no original creation token", directory)
}

func (p *shutdownLeaseDriverProbe) cleanup(t *testing.T) {
	t.Helper()
	if p.directory == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	closeErr := p.release(ctx)
	if closeErr != nil {
		t.Errorf("retained driver diagnostics %s: %v", p.directory.Path(), closeErr)
	}
	if finishErr := p.directory.Finish(closeErr == nil); finishErr != nil {
		t.Error(finishErr)
	}
}

func (p *shutdownLeaseDriverProbe) closedOutput() string {
	if p.child == nil {
		return "driver did not start"
	}
	select {
	case <-p.child.Done():
		return p.output.String()
	default:
		return "output retained until exact child Wait"
	}
}

// These fixed native helpers have one process and no descendants. The retained
// directory belongs to the parent test's original token, never this observation.
func (host Host) CleanupFaults(t *testing.T) {
	if os.Getenv("DELEGATE_SHUTDOWN_LEASE_PROOF") != "1" {
		t.Skip("explicit native C3 driver cleanup faults")
	}
	for _, mode := range []string{"driver-early", "driver-retained"} {
		if !t.Run(mode, func(t *testing.T) { host.testShutdownLeaseDriverCleanupFault(t, mode) }) {
			return
		}
	}
}

func (host Host) testShutdownLeaseDriverCleanupFault(t *testing.T, mode string) {
	probe := &shutdownLeaseDriverProbe{host: host}
	var inner *fixturepath.Directory
	t.Cleanup(func() { finishShutdownLeaseCleanupFault(t, probe, inner) })
	var err error
	probe.directory, err = fixturepath.New()
	if err != nil {
		t.Fatal(err)
	}
	if mode == "driver-retained" {
		inner, err = fixturepath.New()
		if err != nil {
			t.Fatal(err)
		}
	}
	command, err := leasewire.Command(probe.directory.Path(), mode, "", "", time.Now().Add(20*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if inner != nil {
		command.Env = append(command.Env, "DELEGATE_SHUTDOWN_LEASE_RETAIN_DIRECTORY="+inner.Path())
	}
	if err = lifetimesession.ConfigureIndependentSession(command); err != nil {
		t.Fatal(err)
	}
	command.Stdout, command.Stderr = &probe.output, &probe.output
	probe.child, err = host.Kill.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = leasewire.WaitFile(ctx, probe.directory.Path(), "entered.json"); err != nil {
		t.Fatal(err)
	}
	releaseErr := probe.release(ctx)
	if _, err = probe.directory.Stat("driver.closed"); err != nil {
		t.Fatalf("driver was killed before its cooperative cleanup: %v", err)
	}
	select {
	case <-probe.child.Done():
	default:
		t.Fatal("cleanup returned before exact driver Wait")
	}
	if err = processwatch.WaitProcessAbsent(ctx, probe.child.Reference()); err != nil {
		t.Fatal(err)
	}
	if releaseErr == nil {
		t.Fatal("cleanup accepted incomplete native driver evidence")
	}
	if mode == "driver-early" {
		requireShutdownLeaseUnknownDriver(t, releaseErr, probe.child.Reference())
	} else {
		requireShutdownLeaseRetainedInner(t, releaseErr, inner)
	}
	if err = probe.directory.Check(); err != nil {
		t.Fatalf("cleanup disposed unknown/retained outer diagnostics: %v", err)
	}
	t.Logf("expected conservative cleanup refusal: %v", releaseErr)
}

func requireShutdownLeaseUnknownDriver(t *testing.T, fault error, ref processidentity.ProcessRef) {
	t.Helper()
	if !errors.Is(fault, os.ErrNotExist) {
		t.Fatalf("missing readiness lost its read cause: %v", fault)
	}
	for _, required := range []string{"actors UNKNOWN", "inner directory UNKNOWN", strconv.Itoa(ref.PID()), ref.StartToken()} {
		if !strings.Contains(fault.Error(), required) {
			t.Fatalf("missing-ready diagnostic %q lacks %q", fault, required)
		}
	}
}

func requireShutdownLeaseRetainedInner(t *testing.T, fault error, inner *fixturepath.Directory) {
	t.Helper()
	if !strings.Contains(fault.Error(), inner.Path()) || !strings.Contains(fault.Error(), "retained") {
		t.Fatalf("inner directory omitted from diagnostic: %v", fault)
	}
	if err := inner.Check(); err != nil {
		t.Fatalf("cleanup altered parent-owned inner fixture: %v", err)
	}
	if _, err := inner.Stat("fixture-member"); err != nil {
		t.Fatal(err)
	}
}

func finishShutdownLeaseCleanupFault(t *testing.T, probe *shutdownLeaseDriverProbe, inner *fixturepath.Directory) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	closeErr := probe.stopDriver(ctx)
	if probe.child != nil {
		closeErr = errors.Join(closeErr, processwatch.WaitProcessAbsent(ctx, probe.child.Reference()))
	}
	if closeErr != nil {
		t.Errorf("retained native cleanup fault fixture: %v", closeErr)
	}
	// The test creator still holds both ORIGINAL creation tokens. This is not
	// deletion based on ready.json, and runs only after its sole actor is absent.
	if inner != nil {
		if err := inner.Finish(closeErr == nil); err != nil {
			t.Error(err)
		}
	}
	if probe.directory != nil {
		if err := probe.directory.Finish(closeErr == nil); err != nil {
			t.Error(err)
		}
	}
}
