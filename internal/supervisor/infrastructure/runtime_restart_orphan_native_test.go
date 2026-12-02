package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const runtimeOrphanChildArgument = "--runtime-restart-orphan-child"

// This fault-model proof uses the real private daemon, journal and native
// process identities, with the existing component-only entry host. It does not
// establish managed-image eligibility or a repaired public CLI workflow.
func TestRuntimeRestartNativeOrphanSurvivesOwnerSelfExit(t *testing.T) {
	client, daemon := os.Getenv("DELEGATE_TEST_PUEUE"), os.Getenv("DELEGATE_TEST_PUEUED")
	if client == "" || daemon == "" {
		t.Skip("native orphan proof requires the installed Pueue testkit pair")
	}
	base, err := os.MkdirTemp("/tmp", "dr198-")
	if err != nil {
		t.Fatal(err)
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &runtimeOrphanNative{base: base, basePin: pin}
	t.Cleanup(func() { fixture.cleanup(t) })
	fixture.parentInfo, err = os.Stat(filepath.Dir(base))
	if err != nil {
		t.Fatal(err)
	}
	fixture.runChild(t)
	fixture.observe(t)
	t.Log("component owner exited itself after canonical successor birth; the exact orphan daemon remained responsive, and the original restart token remained pending")
}

type runtimeOrphanNative struct {
	base       string
	basePin    *os.File
	rootPin    *os.File
	parentInfo os.FileInfo
	record     runtimeOrphanRecord
	client     *pueue.Client
	child      *exec.Cmd
	joined     bool
}

type runtimeOrphanRecord struct {
	Root        string                        `json:"root"`
	From        pueue.RuntimeRestartReference `json:"from"`
	Successor   pueue.RuntimeRestartReference `json:"successor"`
	OwnerPID    int                           `json:"owner_pid"`
	OwnerStart  string                        `json:"owner_start"`
	DaemonPID   int                           `json:"daemon_pid"`
	DaemonStart string                        `json:"daemon_start"`
}

func (f *runtimeOrphanNative) runChild(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f.child = exec.Command(self, "-test.run=^TestRuntimeRestartNativeOrphanChild$", "-test.timeout=90s", "--", runtimeOrphanChildArgument, f.base)
	f.child.Env = replaceRuntimeOrphanHome(os.Environ(), f.base)
	var output bytes.Buffer
	f.child.Stdout, f.child.Stderr = &output, &output
	if err = f.child.Start(); err != nil {
		t.Fatal(err)
	}
	waitErr := f.child.Wait()
	f.joined = true
	data, readErr := os.ReadFile(filepath.Join(f.base, "orphan.json"))
	if readErr == nil {
		readErr = json.Unmarshal(data, &f.record)
	}
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) || exit.ExitCode() != 78 || readErr != nil {
		t.Fatalf("fixture self-exit gate failed: exit=%v record=%v output=%.4096s", waitErr, readErr, output.String())
	}
	if err = f.pinRoot(); err != nil {
		t.Fatalf("fixture root identity: %v", err)
	}
}

func replaceRuntimeOrphanHome(environment []string, home string) []string {
	result := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if len(entry) < 5 || entry[:5] != "HOME=" {
			result = append(result, entry)
		}
	}
	return append(result, "HOME="+home)
}

func (f *runtimeOrphanNative) pinRoot() error {
	if filepath.Dir(f.record.Root) != f.base || filepath.Base(f.record.Root) == "." {
		return ErrIdentity
	}
	info, err := os.Lstat(f.record.Root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.Join(ErrIdentity, err)
	}
	f.rootPin, err = os.Open(f.record.Root)
	return err
}

func (f *runtimeOrphanNative) observe(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f.observeQueue(t, ctx)
}

func (f *runtimeOrphanNative) observeQueue(t *testing.T, ctx context.Context) {
	t.Helper()
	binding, found, err := pueue.ReadPrivateSupervisorBinding(f.record.Root)
	if err != nil || !found {
		t.Fatalf("orphan daemon binding unavailable: found=%t err=%v", found, err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := supervisorfixture.WaitForEmptySnapshot(ctx, func(attempt context.Context) (pueue.QueueSnapshot, error, error) {
		return f.readOrphanSnapshot(attempt, binding, self)
	})
	if err != nil || len(snapshot.Jobs) != 0 {
		t.Fatalf("orphan daemon did not answer an empty complete status: jobs=%d err=%v", len(snapshot.Jobs), err)
	}
	pending, err := pueue.PrivateRuntimeRestartPending(ctx, f.record.Root)
	if err != nil || !pending {
		t.Fatalf("orphan restart silently lost admission fence: pending=%t err=%v", pending, err)
	}
}

func (f *runtimeOrphanNative) readOrphanSnapshot(ctx context.Context, binding task.SupervisorRef, executable string) (pueue.QueueSnapshot, error, error) {
	if err := f.validateOrphanSnapshot(ctx, binding); err != nil {
		return pueue.QueueSnapshot{}, err, nil
	}
	client, err := pueue.NewClient(binding, pueue.Options{ControlOwnerExecutable: executable, WaitForPendingClose: true})
	if err != nil {
		return pueue.QueueSnapshot{}, err, nil
	}
	f.client = client // The failed attempt's owner remains reachable by cleanup.
	snapshot, readErr := client.Snapshot(ctx)
	if readErr == nil {
		readErr = f.validateOrphanSnapshot(ctx, binding)
	}
	return snapshot, readErr, client.CloseAfterPending(readErr)
}

func (f *runtimeOrphanNative) validateOrphanSnapshot(ctx context.Context, binding task.SupervisorRef) error {
	if err := f.verifyOwnedPaths(); err != nil {
		return err
	}
	for _, process := range []struct {
		pid     int
		start   string
		present bool
	}{{f.record.OwnerPID, f.record.OwnerStart, false}, {f.record.DaemonPID, f.record.DaemonStart, true}} {
		reference, err := lifetime.NewProcessRef(process.pid, process.start)
		if err != nil {
			return err
		}
		present, err := lifetime.ProcessPresent(reference)
		if err != nil || present != process.present {
			return errors.Join(ErrIdentity, err)
		}
	}
	observed, err := pueue.ObservePrivateRuntimeRestart(ctx, f.record.Root, f.record.From)
	want := pueue.PrivateRuntimeRestartObservation{From: f.record.From, Binding: binding, Phase: pueue.RuntimeRestartSuccessorAccepted, Successor: f.record.Successor, SuccessorBirthRecorded: true}
	if err != nil || observed != want {
		return errors.Join(ErrIdentity, err)
	}
	pending, err := pueue.PrivateRuntimeRestartPending(ctx, f.record.Root)
	if err != nil || !pending {
		return errors.Join(ErrIdentity, err)
	}
	return ctx.Err()
}

func (f *runtimeOrphanNative) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cleanupErr := f.closeDaemon(ctx)
	if f.child != nil && f.child.Process != nil && !f.joined {
		cleanupErr = errors.Join(cleanupErr, errors.New("fixture child has not been joined"))
	}
	if cleanupErr == nil {
		cleanupErr = f.removeOwnedPaths()
	}
	if cleanupErr != nil {
		t.Errorf("retained native orphan fixture %s: %v", f.base, cleanupErr)
	}
}

func (f *runtimeOrphanNative) closeDaemon(ctx context.Context) error {
	if f.record.Root == "" {
		if f.child != nil && f.child.Process != nil {
			return errors.New("fixture child metadata unavailable; closure is unverified")
		}
		return nil
	}
	if err := f.verifyOwnedPaths(); err != nil {
		return err
	}
	binding, found, err := pueue.ReadPrivateSupervisorBinding(f.record.Root)
	if err != nil || !found {
		return errors.Join(ErrIdentity, err)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	err = pueue.WithExistingBootstrapLockContext(ctx, f.record.Root, func(locked context.Context) error {
		if identityErr := f.verifyOwnedPaths(); identityErr != nil {
			return identityErr
		}
		return f.shutdownDaemonLocked(locked, binding, self)
	})
	if f.client != nil {
		err = errors.Join(err, f.client.CloseAfterPending(err))
	}
	if err != nil {
		return err
	}
	reference, err := lifetime.NewProcessRef(f.record.DaemonPID, f.record.DaemonStart)
	if err != nil {
		return err
	}
	return lifetime.WaitProcessAbsent(ctx, reference)
}

// The caller retains the actual bootstrap exclusion through command completion.
func (f *runtimeOrphanNative) shutdownDaemonLocked(ctx context.Context, binding task.SupervisorRef, executable string) error {
	client, bindErr := pueue.BindSaved(ctx, binding, pueue.Options{ControlOwnerExecutable: executable, WaitForPendingClose: true})
	if bindErr != nil {
		if client != nil {
			bindErr = errors.Join(bindErr, client.CloseAfterPending(bindErr))
		}
		return bindErr
	}
	snapshot, cleanupErr := client.Snapshot(ctx)
	if cleanupErr == nil && len(snapshot.Jobs) != 0 {
		cleanupErr = ErrIdentity
	}
	if cleanupErr == nil {
		cleanupErr = client.Shutdown(ctx)
	}
	if cleanupErr == nil {
		cleanupErr = client.WaitUnavailable(ctx)
	}
	return errors.Join(cleanupErr, client.CloseAfterPending(cleanupErr))
}

func (f *runtimeOrphanNative) removeOwnedPaths() error {
	if err := f.verifyOwnedPaths(); err != nil {
		return err
	}
	if err := os.RemoveAll(f.base); err != nil {
		return err
	}
	var result error
	for _, pin := range []*os.File{f.rootPin, f.basePin} {
		if pin != nil {
			result = errors.Join(result, pin.Close())
		}
	}
	return result
}

func (f *runtimeOrphanNative) verifyOwnedPaths() error {
	if f.basePin == nil {
		return ErrIdentity
	}
	parent, err := os.Lstat(filepath.Dir(f.base))
	if err != nil || f.parentInfo == nil || !os.SameFile(f.parentInfo, parent) {
		return errors.Join(ErrIdentity, err)
	}
	if f.record.Root != "" && f.rootPin == nil {
		return ErrIdentity
	}
	for _, pin := range []*os.File{f.rootPin, f.basePin} {
		if pin == nil {
			continue
		}
		original, err := pin.Stat()
		if err != nil {
			return err
		}
		current, err := os.Lstat(pin.Name())
		if err != nil || !os.SameFile(original, current) {
			return errors.Join(ErrIdentity, err)
		}
	}
	return nil
}

// Only the explicitly selected test subprocess may reach the self-exit hook.
// os.Exit here deliberately bypasses its real daemon Wait cleanup. No external
// signal or production runtime switch participates in this fault model.
func TestRuntimeRestartNativeOrphanChild(t *testing.T) {
	index := slices.Index(os.Args, runtimeOrphanChildArgument)
	if index < 0 {
		return
	}
	if index+2 != len(os.Args) || !filepath.IsAbs(os.Args[index+1]) {
		t.Fatal("invalid native orphan fixture invocation")
	}
	base := os.Args[index+1]
	native := &runtimeNativeExpiry{}
	native.f = newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{restart: native.prepare}, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
	t.Cleanup(func() { native.cleanup(t) })
	native.initialize(t, os.Getenv("DELEGATE_TEST_PUEUE"), os.Getenv("DELEGATE_TEST_PUEUED"))
	native.options.PrivateGenerationGuard = runtimeOrphanExitGuard{native: native, base: base}
	_, _, err := native.prepare(t.Context(), native.f.entry.operation, LaunchContext{}, StartupReference{}, native.f.entry.grant, native.f.server.waits)
	t.Fatalf("canonical successor birth did not enter abrupt self-exit hook: %v", err)
}

type runtimeOrphanExitGuard struct {
	native *runtimeNativeExpiry
	base   string
}

func (g runtimeOrphanExitGuard) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	if err := g.native.f.entry.grant.GuardPrivateGenerationCommit(ctx, root, commit); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, ".supervisor", "bootstrap.pending"))
	if err != nil {
		return err
	}
	var record struct {
		Restart *struct {
			Phase    string `json:"phase"`
			NewPID   int    `json:"new_pid"`
			NewStart string `json:"new_process_start"`
		} `json:"runtime_restart"`
	}
	if err = json.Unmarshal(data, &record); err != nil {
		return err
	}
	if record.Restart == nil || record.Restart.Phase != "successor_accepted" || record.Restart.NewPID <= 0 {
		return nil
	}
	owner, err := lifetime.ObserveProcess(os.Getpid())
	if err != nil {
		return err
	}
	witness := runtimeOrphanRecord{
		Root: root, From: g.native.from, Successor: g.native.successor,
		OwnerPID: owner.PID(), OwnerStart: owner.StartToken(), DaemonPID: record.Restart.NewPID, DaemonStart: record.Restart.NewStart,
	}
	encoded, err := json.Marshal(witness)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(g.base, "orphan.json"), encoded, 0o600); err != nil {
		return err
	}
	os.Exit(78)
	return errors.New("fixture self-exit returned")
}
