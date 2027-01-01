package helper

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/callerfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/preflight"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/reaper"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relayfixture"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// exitedProcess is a real, already reaped process identity: a helper that
// has exited.
func exitedProcess(t *testing.T) processidentity.ProcessRef {
	t.Helper()
	command := exec.Command("/usr/bin/true")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	ref, err := processwatch.ObserveStartedProcess(command.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Wait(); err != nil {
		t.Fatal(err)
	}
	return ref
}

func helperObservation(t *testing.T, session macsession.Status) func(string) (helperFacts, error) {
	self := exitedProcess(t)
	return func(stateRoot string) (helperFacts, error) {
		bootID, err := bootid.Current()
		return helperFacts{self: self, session: preflight.Facts{StateRoot: stateRoot, UID: os.Getuid(), BootID: bootID, Now: time.Now(), Session: session}}, err
	}
}

func TestEstablishRelaysExactRequestAndCleansUp(t *testing.T) {
	launcher := &callerfixture.Launcher{}
	fixture := callerfixture.New(t, launcher)
	var forwarded Forwarded
	launcher.OnSubmit = func(dir string) {
		err := runHelper(t.Context(), dir, func(ctx context.Context, request Forwarded) (infrapreparation.EstablishedOwner, error) {
			if _, finite := ctx.Deadline(); !finite {
				t.Error("helper establishment has no deadline")
			}
			if _, err := os.Lstat(filepath.Join(dir, "environment")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("environment still on disk during establishment: %v", err)
			}
			forwarded = request
			return relayfixture.Owner(), nil
		}, unclassified, helperObservation(t, macsession.StatusGUI))
		if err != nil {
			t.Error(err)
		}
	}
	owner, err := guisession.Establish(t.Context(), fixture.Params)
	if err != nil || owner != relayfixture.Owner() {
		t.Fatalf("owner %+v err %v", owner, err)
	}
	got := forwarded.Establishment
	if forwarded.Root != fixture.Root || forwarded.RootID != relayfixture.RootID || got.Context != relayfixture.Context() ||
		got.Initial.Kind != infrastartup.InitialEnsureOwn || !got.Deadline.Equal(fixture.Params.Deadline) || !slices.Equal(got.Environment, fixture.Env) {
		t.Fatalf("forwarded %+v", forwarded)
	}
	if len(launcher.Submitted) != 1 || !slices.Equal(launcher.Removed, launcher.Submitted) {
		t.Fatalf("submitted %v removed %v", launcher.Submitted, launcher.Removed)
	}
	fixture.RequireAreaEmpty(t)
}

// TestConcurrentReaperKeepsAnotherCallersPublishedResult covers a second cold
// caller reaping while the first caller has not yet read its helper's result.
func TestConcurrentReaperKeepsAnotherCallersPublishedResult(t *testing.T) {
	launcher := &callerfixture.Launcher{}
	fixture := callerfixture.New(t, launcher)
	facts := helperObservation(t, macsession.StatusGUI)
	launcher.OnSubmit = func(dir string) {
		runHelperForTest(t, dir, facts, nil)
		other, err := relay.OpenArea(fixture.Root, false)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() {
			if closeErr := other.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		if err = reaper.ReapArea(t.Context(), other, launcher, time.Now()); err != nil {
			t.Error(err)
		}
	}
	owner, err := guisession.Establish(t.Context(), fixture.Params)
	if err != nil || owner != relayfixture.Owner() {
		t.Fatalf("owner %+v err %v", owner, err)
	}
	fixture.RequireAreaEmpty(t)
}

func TestEstablishFallsBackOnlyWhenNoHelperRanOwnerWork(t *testing.T) {
	failed := errors.New("launchctl refused")
	cases := map[string]struct {
		launcher func(*callerfixture.Launcher, callerfixture.Fixture, *testing.T)
		want     error
	}{
		"no gui domain":                {func(l *callerfixture.Launcher, _ callerfixture.Fixture, _ *testing.T) { l.AvailableErr = failed }, guisession.ErrUnavailable},
		"submit refused and withdrawn": {func(l *callerfixture.Launcher, _ callerfixture.Fixture, _ *testing.T) { l.SubmitErr = failed }, guisession.ErrUnavailable},
		"submit refused, withdrawal failed": {func(l *callerfixture.Launcher, _ callerfixture.Fixture, _ *testing.T) {
			l.SubmitErr, l.RemoveErr = failed, failed
		}, guisession.ErrUnresolved},
		"submit refused after helper claimed": {func(l *callerfixture.Launcher, f callerfixture.Fixture, t *testing.T) {
			l.SubmitErr = failed
			l.OnSubmit = func(dir string) { callerfixture.WriteClaim(t, dir, exitedProcess(t)) }
		}, guisession.ErrUnresolved},
		"helper outside gui session": {func(l *callerfixture.Launcher, f callerfixture.Fixture, t *testing.T) {
			l.OnSubmit = func(dir string) {
				runHelperForTest(t, dir, helperObservation(t, macsession.StatusNonGUI), nil)
				if _, err := os.Lstat(filepath.Join(dir, "environment")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("rejected helper left the caller environment: %v", err)
				}
			}
		}, guisession.ErrUnavailable},
		"helper establishment failed": {func(l *callerfixture.Launcher, f callerfixture.Fixture, t *testing.T) {
			l.OnSubmit = func(dir string) { runHelperForTest(t, dir, helperObservation(t, macsession.StatusGUI), failed) }
		}, guisession.ErrUnresolved},
		"helper exited without result": {func(l *callerfixture.Launcher, _ callerfixture.Fixture, t *testing.T) {
			l.OnSubmit = func(dir string) { callerfixture.WriteClaim(t, dir, exitedProcess(t)) }
		}, guisession.ErrUnresolved},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			launcher := &callerfixture.Launcher{}
			fixture := callerfixture.New(t, launcher)
			fixture.Params.Report = func(error) {}
			tc.launcher(launcher, fixture, t)
			_, err := guisession.Establish(t.Context(), fixture.Params)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
			if errors.Is(err, guisession.ErrUnavailable) && errors.Is(err, guisession.ErrUnresolved) {
				t.Fatal("outcome is both unavailable and unresolved")
			}
		})
	}
}

func unclassified(error) string { return "" }

func runHelperForTest(t *testing.T, dir string, facts func(string) (helperFacts, error), establishErr error) {
	t.Helper()
	runClassifiedHelperForTest(t, dir, facts, establishErr, unclassified)
}

func runClassifiedHelperForTest(t *testing.T, dir string, facts func(string) (helperFacts, error), establishErr error, classify ClassifyFunc) {
	t.Helper()
	err := runHelper(t.Context(), dir, func(context.Context, Forwarded) (infrapreparation.EstablishedOwner, error) {
		return relayfixture.Owner(), establishErr
	}, classify, facts)
	if !errors.Is(err, establishErr) {
		t.Errorf("helper err %v", err)
	}
}

func TestHelperFailureCarriesOnlyClosedReason(t *testing.T) {
	failed := errors.New("state root unreadable")
	for reported, want := range map[string]infrapreparation.PreparationReason{
		string(infrapreparation.PreparationReasonStateUnreadable): infrapreparation.PreparationReasonStateUnreadable,
		"/private/path leaked": "",
	} {
		launcher := &callerfixture.Launcher{}
		fixture := callerfixture.New(t, launcher)
		launcher.OnSubmit = func(dir string) {
			runClassifiedHelperForTest(t, dir, helperObservation(t, macsession.StatusGUI), failed, func(err error) string {
				if !errors.Is(err, failed) {
					t.Errorf("classified %v", err)
				}
				return reported
			})
		}
		_, err := guisession.Establish(t.Context(), fixture.Params)
		var helperFailure *guisession.EstablishmentFailedError
		if !errors.As(err, &helperFailure) || helperFailure.Reason != want || !errors.Is(err, guisession.ErrUnresolved) {
			t.Fatalf("reported %q: err %v", reported, err)
		}
		fixture.RequireAreaEmpty(t)
	}
}

// The caller of a helper that only waited for another command's start gets
// that answer, through the supervisor's own classification on the way out.
func TestHelperThatOnlyWaitedReturnsTheStartInProgress(t *testing.T) {
	contention := startcontention.InProgress(task.ErrLockBusy)
	for name, test := range map[string]struct {
		cause   error
		waiting bool
	}{
		"waited":                {contention, true},
		"waited, then a fault":  {errors.Join(contention, errors.New("target close failed")), false},
		"another lock was busy": {task.ErrLockBusy, false},
	} {
		t.Run(name, func(t *testing.T) {
			launcher := &callerfixture.Launcher{}
			fixture := callerfixture.New(t, launcher)
			launcher.OnSubmit = func(dir string) {
				runClassifiedHelperForTest(t, dir, helperObservation(t, macsession.StatusGUI), test.cause, diagnostic.FailureReason)
			}
			_, err := guisession.Establish(t.Context(), fixture.Params)
			if startcontention.Only(err) != test.waiting || errors.Is(err, guisession.ErrUnresolved) == test.waiting || errors.Is(err, guisession.ErrUnavailable) {
				t.Fatalf("caller error: %v", err)
			}
			fixture.RequireAreaEmpty(t)
		})
	}
}
