package guisession

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// fakeLauncher records launchctl decisions; onSubmit plays the launchd job.
type fakeLauncher struct {
	mu           sync.Mutex
	availableErr error
	submitErr    error
	removeErr    error
	submitted    []string
	removed      []string
	onSubmit     func(requestDir string)
}

func (f *fakeLauncher) Available(context.Context) error { return f.availableErr }

func (f *fakeLauncher) Submit(_ context.Context, label, plistPath string) error {
	f.mu.Lock()
	f.submitted = append(f.submitted, label)
	f.mu.Unlock()
	if f.onSubmit != nil {
		f.onSubmit(filepath.Dir(plistPath))
	}
	return f.submitErr
}

func (f *fakeLauncher) Remove(_ context.Context, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, label)
	return f.removeErr
}

// exitedProcess is a real, already reaped process identity: a helper that
// has exited.
func exitedProcess(t *testing.T) lifetime.ProcessRef {
	t.Helper()
	command := exec.Command("/usr/bin/true")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	ref, err := lifetime.ObserveStartedProcess(command.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Wait(); err != nil {
		t.Fatal(err)
	}
	return ref
}

type relayFixture struct {
	root   string
	params Params
	env    []string
}

func newRelayFixture(t *testing.T, launcher Launcher) relayFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=/Users/x", "TOKEN=caf\xe9"}
	return relayFixture{root: root, env: env, params: Params{
		Root: root, RootID: testRootID, UID: os.Getuid(), Context: testContext,
		Deadline: time.Now().Add(10 * time.Second), Environment: env,
		Runner: "/usr/local/bin/delegate-run", Launcher: launcher,
		Report: func(err error) { t.Errorf("cleanup reported %v", err) },
	}}
}

func (f relayFixture) helperFacts(t *testing.T, session macsession.Status) func(string) (helperFacts, error) {
	self := exitedProcess(t)
	return func(stateRoot string) (helperFacts, error) {
		bootID, err := lifetime.BootID()
		return helperFacts{self: self, stateRoot: stateRoot, uid: os.Getuid(), bootID: bootID, now: time.Now(), session: session}, err
	}
}

func (f relayFixture) requireAreaEmpty(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.root, areaName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("relay area retains %v", entries)
	}
}

func TestEstablishRelaysExactRequestAndCleansUp(t *testing.T) {
	launcher := &fakeLauncher{}
	fixture := newRelayFixture(t, launcher)
	var forwarded Forwarded
	launcher.onSubmit = func(dir string) {
		err := runHelper(t.Context(), dir, func(ctx context.Context, request Forwarded) (infrastructure.EstablishedOwner, error) {
			if _, finite := ctx.Deadline(); !finite {
				t.Error("helper establishment has no deadline")
			}
			if _, err := os.Lstat(filepath.Join(dir, environmentName)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("environment still on disk during establishment: %v", err)
			}
			forwarded = request
			return testOwner, nil
		}, unclassified, fixture.helperFacts(t, macsession.StatusGUI))
		if err != nil {
			t.Error(err)
		}
	}
	owner, err := Establish(t.Context(), fixture.params)
	if err != nil || owner != testOwner {
		t.Fatalf("owner %+v err %v", owner, err)
	}
	got := forwarded.Establishment
	if forwarded.Root != fixture.root || forwarded.RootID != testRootID || got.Context != testContext ||
		got.Initial.Kind != infrastructure.InitialEnsureOwn || !got.Deadline.Equal(fixture.params.Deadline) || !slices.Equal(got.Environment, fixture.env) {
		t.Fatalf("forwarded %+v", forwarded)
	}
	if len(launcher.submitted) != 1 || !slices.Equal(launcher.removed, launcher.submitted) {
		t.Fatalf("submitted %v removed %v", launcher.submitted, launcher.removed)
	}
	fixture.requireAreaEmpty(t)
}

// TestConcurrentReaperKeepsAnotherCallersPublishedResult covers a second cold
// caller reaping while the first caller has not yet read its helper's result.
func TestConcurrentReaperKeepsAnotherCallersPublishedResult(t *testing.T) {
	launcher := &fakeLauncher{}
	fixture := newRelayFixture(t, launcher)
	facts := fixture.helperFacts(t, macsession.StatusGUI)
	launcher.onSubmit = func(dir string) {
		runHelperForTest(t, dir, facts, nil)
		other, err := openArea(fixture.root, false)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() {
			if closeErr := other.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		if err = reapArea(t.Context(), other, launcher, time.Now()); err != nil {
			t.Error(err)
		}
	}
	owner, err := Establish(t.Context(), fixture.params)
	if err != nil || owner != testOwner {
		t.Fatalf("owner %+v err %v", owner, err)
	}
	fixture.requireAreaEmpty(t)
}

func TestEstablishFallsBackOnlyWhenNoHelperRanOwnerWork(t *testing.T) {
	failed := errors.New("launchctl refused")
	cases := map[string]struct {
		launcher func(*fakeLauncher, relayFixture, *testing.T)
		want     error
	}{
		"no gui domain":                {func(l *fakeLauncher, _ relayFixture, _ *testing.T) { l.availableErr = failed }, ErrUnavailable},
		"submit refused and withdrawn": {func(l *fakeLauncher, _ relayFixture, _ *testing.T) { l.submitErr = failed }, ErrUnavailable},
		"submit refused, withdrawal failed": {func(l *fakeLauncher, _ relayFixture, _ *testing.T) {
			l.submitErr, l.removeErr = failed, failed
		}, ErrUnresolved},
		"submit refused after helper claimed": {func(l *fakeLauncher, f relayFixture, t *testing.T) {
			l.submitErr = failed
			l.onSubmit = func(dir string) { writeClaimForTest(t, dir, exitedProcess(t)) }
		}, ErrUnresolved},
		"helper outside gui session": {func(l *fakeLauncher, f relayFixture, t *testing.T) {
			l.onSubmit = func(dir string) {
				runHelperForTest(t, dir, f.helperFacts(t, macsession.StatusNonGUI), nil)
				if _, err := os.Lstat(filepath.Join(dir, environmentName)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("rejected helper left the caller environment: %v", err)
				}
			}
		}, ErrUnavailable},
		"helper establishment failed": {func(l *fakeLauncher, f relayFixture, t *testing.T) {
			l.onSubmit = func(dir string) { runHelperForTest(t, dir, f.helperFacts(t, macsession.StatusGUI), failed) }
		}, ErrUnresolved},
		"helper exited without result": {func(l *fakeLauncher, _ relayFixture, t *testing.T) {
			l.onSubmit = func(dir string) { writeClaimForTest(t, dir, exitedProcess(t)) }
		}, ErrUnresolved},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			launcher := &fakeLauncher{}
			fixture := newRelayFixture(t, launcher)
			fixture.params.Report = func(error) {}
			tc.launcher(launcher, fixture, t)
			_, err := Establish(t.Context(), fixture.params)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
			if errors.Is(err, ErrUnavailable) && errors.Is(err, ErrUnresolved) {
				t.Fatal("outcome is both unavailable and unresolved")
			}
		})
	}
}

func TestEstablishWithoutHelperEndsAtDeadline(t *testing.T) {
	launcher := &fakeLauncher{}
	fixture := newRelayFixture(t, launcher)
	fixture.params.Deadline = time.Now().Add(150 * time.Millisecond)
	_, err := Establish(t.Context(), fixture.params)
	if !errors.Is(err, ErrUnresolved) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	fixture.requireAreaEmpty(t)
}

func TestEstablishRefusesSharedRelayArea(t *testing.T) {
	launcher := &fakeLauncher{}
	fixture := newRelayFixture(t, launcher)
	if err := os.Mkdir(filepath.Join(fixture.root, areaName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Establish(t.Context(), fixture.params); !errors.Is(err, ErrUnavailable) || !errors.Is(err, errInsecureArea) {
		t.Fatalf("err %v", err)
	}
	if len(launcher.submitted) != 0 {
		t.Fatal("job submitted through a shared relay area")
	}
}

func TestReaperKeepsLiveAndInFlightRequests(t *testing.T) {
	launcher := &fakeLauncher{}
	fixture := newRelayFixture(t, launcher)
	area, err := openArea(fixture.root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := area.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	bootID, err := lifetime.BootID()
	if err != nil {
		t.Fatal(err)
	}
	stage := func(deadline time.Time) string {
		p := fixture.params
		p.Deadline = deadline
		nonce, stageErr := stageRequest(area, p, p.request(bootID))
		if stageErr != nil {
			t.Fatal(stageErr)
		}
		return nonce
	}
	expired := stage(time.Now().Add(-time.Second))
	inFlight := stage(time.Now().Add(time.Hour))
	live := stage(time.Now().Add(-time.Second))
	self, err := lifetime.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	writeClaimForTest(t, filepath.Join(fixture.root, areaName, live), self)
	if err = reapArea(t.Context(), area, launcher, time.Now()); err != nil {
		t.Fatal(err)
	}
	for nonce, kept := range map[string]bool{expired: false, inFlight: true, live: true} {
		_, statErr := os.Lstat(filepath.Join(fixture.root, areaName, nonce))
		if (statErr == nil) != kept {
			t.Fatalf("%s kept=%t stat %v", nonce, kept, statErr)
		}
	}
	if !slices.Equal(launcher.removed, []string{label(expired)}) {
		t.Fatalf("withdrew %v", launcher.removed)
	}
}

func writeClaimForTest(t *testing.T, dir string, self lifetime.ProcessRef) {
	t.Helper()
	bootID, err := lifetime.BootID()
	if err != nil {
		t.Fatal(err)
	}
	handle, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := handle.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = claimRequest(handle, helperFacts{self: self, bootID: bootID}); err != nil {
		t.Fatal(err)
	}
}

func unclassified(error) string { return "" }

func runHelperForTest(t *testing.T, dir string, facts func(string) (helperFacts, error), establishErr error) {
	t.Helper()
	runClassifiedHelperForTest(t, dir, facts, establishErr, unclassified)
}

func runClassifiedHelperForTest(t *testing.T, dir string, facts func(string) (helperFacts, error), establishErr error, classify ClassifyFunc) {
	t.Helper()
	err := runHelper(t.Context(), dir, func(context.Context, Forwarded) (infrastructure.EstablishedOwner, error) {
		return testOwner, establishErr
	}, classify, facts)
	if !errors.Is(err, establishErr) {
		t.Errorf("helper err %v", err)
	}
}

func TestHelperFailureCarriesOnlyClosedReason(t *testing.T) {
	failed := errors.New("state root unreadable")
	for reported, want := range map[string]infrastructure.PreparationReason{
		string(infrastructure.PreparationReasonStateUnreadable): infrastructure.PreparationReasonStateUnreadable,
		"/private/path leaked": "",
	} {
		launcher := &fakeLauncher{}
		fixture := newRelayFixture(t, launcher)
		launcher.onSubmit = func(dir string) {
			runClassifiedHelperForTest(t, dir, fixture.helperFacts(t, macsession.StatusGUI), failed, func(err error) string {
				if !errors.Is(err, failed) {
					t.Errorf("classified %v", err)
				}
				return reported
			})
		}
		_, err := Establish(t.Context(), fixture.params)
		var helperFailure *EstablishmentFailedError
		if !errors.As(err, &helperFailure) || helperFailure.Reason != want || !errors.Is(err, ErrUnresolved) {
			t.Fatalf("reported %q: err %v", reported, err)
		}
		fixture.requireAreaEmpty(t)
	}
}
