package installationupgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerhost"
	gateway "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func unexpectedLaunch(t *testing.T) func(string) services.Start {
	t.Helper()
	return func(string) services.Start {
		return func(context.Context, string, []string) error {
			t.Fatal("launched a host without a valid handoff")
			return nil
		}
	}
}

func interrupted(t *testing.T, decision activation.Phase) activation.Change {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "bin")
	if err = os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	// Mode-only existing roles. The deliberately missing candidate must
	// fail verification before any execution or activation.
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		if err = os.WriteFile(filepath.Join(bin, role), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	i := activation.Installation{Channel: "shell", Bin: bin}
	before, err := selector.Inspect(i)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := selector.Parent(i)
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{filepath.Join(home, "one"), filepath.Join(home, "two")}
	c := activation.Change{Operation: "upgrade-v1:" + strings.Repeat("a", 32), Installation: i, Roots: roots, Target: filepath.Join(parent, "0.14.2-missing")}
	p := plan{Before: before, Policy: policy.Wait, OldVersion: "0.14.1", Version: "0.14.2", ArchiveSHA256: strings.Repeat("b", 64), Armed: decision != activation.Offered}
	for _, root := range roots {
		p.Participants = append(p.Participants, participant{Subject: rootcontrol.Subject{Path: root}})
	}
	err = activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l, plan: p, change: c}
		if decision == activation.Offered {
			return o.save(decision)
		}
		if saveErr := o.save(activation.Preparing); saveErr != nil {
			return saveErr
		}
		if decision == activation.Granted {
			return o.save(decision)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoginRestoresBeforeGrantAndReplaysInterruptedCleanup(t *testing.T) {
	c := interrupted(t, activation.Preparing)
	q := Request{Login: c.Operation}
	rt := Runtime{Login: Recovery{Hosts: unexpectedLaunch(t)}}
	calls := 0
	rt.Login.Disarm = interruptedDisarm(t, c, &calls)
	if _, err := rt.Run(t.Context(), Request{Login: c.Operation + "0"}); !errors.Is(err, activation.ErrConflict) || calls != 0 {
		t.Fatalf("stale login advanced: %v", err)
	}
	got, err := rt.Run(t.Context(), q)
	if !errors.Is(err, os.ErrPermission) || got.Phase != "" || got.State != "restored" || got.Reason != "login_cleanup_pending" || !errors.Is(err, ErrRestored) {
		t.Fatalf("lost completion or cleanup fault: %+v %v", got, err)
	}
	if got.Active != "0.14.1" {
		t.Fatalf("restored version %+v", got)
	}
	got, err = rt.Run(t.Context(), Request{Login: c.Operation, LoginTarget: c.Target})
	if err != nil || got.State != "inactive" || calls != 2 {
		t.Fatalf("restore: %+v %v", got, err)
	}
	assertCleared(t)
	if _, err = rt.Run(t.Context(), q); !errors.Is(err, activation.ErrConflict) || calls != 2 {
		t.Fatalf("duplicate login advanced: %v", err)
	}
}

func assertCleared(t *testing.T) {
	t.Helper()
	state, err := activation.Read()
	if err != nil || state.Change != nil || len(state.Bindings) != 0 {
		t.Fatalf("unexpected change after restore: %+v %v", state, err)
	}
}

func TestMissingReleaseAfterGrantRetainsDecision(t *testing.T) {
	c := interrupted(t, activation.Granted)
	got, err := (Runtime{}).Run(t.Context(), Request{Login: c.Operation})
	if err == nil || got.Phase != activation.Granted || got.State == "ready" || got.Active != "" {
		t.Fatalf("unverified activation: %+v %v", got, err)
	}
	state, err := activation.Read()
	if err != nil || state.Change == nil || state.Change.Phase != activation.Granted || state.Change.Operation != c.Operation {
		t.Fatalf("lost grant %+v %v", state, err)
	}
	for _, root := range c.Roots {
		if !state.ForRoot(root).Paused() {
			t.Fatal("admission reopened while release unavailable")
		}
	}
}

func interruptedDisarm(t *testing.T, c activation.Change, calls *int) func(context.Context, string, string) error {
	t.Helper()
	return func(ctx context.Context, op, target string) error {
		(*calls)++
		state, err := activation.Read()
		if err != nil || op != c.Operation || target != c.Target || state.Change != nil {
			t.Fatalf("unexpected disarm %s %s %+v %v", op, target, state, err)
		}
		if *calls == 1 {
			return os.ErrPermission
		}
		return ctx.Err()
	}
}

func TestMismatchedSavedTargetCannotAuthorizeLogin(t *testing.T) {
	c := interrupted(t, activation.Granted)
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	state.Change.Target = filepath.Join(filepath.Dir(c.Target), "0.14.3-other")
	if _, err = (Runtime{}).Status(t.Context(), state); !errors.Is(err, activation.ErrInvalid) || !slices.Contains(diagnostic.Codes(err), "upgrade_target_mismatch") {
		t.Fatalf("reported inconsistent release: %v", err)
	}
}

func TestGatewayStatusCannotAuthorizeRecoveryWithMissingProfile(t *testing.T) {
	c := interrupted(t, activation.Granted)
	root := c.Roots[0]
	profile := filepath.Join(root, "gateway")
	if err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if err := o.load(l.Snapshot().Change); err != nil {
			return err
		}
		o.plan.Participants[0].Services.Gateways = []gateway.Snapshot{{Root: root, Profile: profile, Active: true}}
		return o.save(activation.Resuming)
	}); err != nil {
		t.Fatal(err)
	}
	before, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	got, err := (Runtime{}).Status(t.Context(), before)
	if err == nil || got.Operation != c.Operation || got.State != "pending" || got.Phase != activation.Resuming ||
		got.Reason != "gateway_source_unverified" || got.Next != "inspect_same_profile" {
		t.Fatalf("unverified profile: %+v %v", got, err)
	}
	after, err := activation.Read()
	if err != nil || after.Change == nil || after.Change.Operation != c.Operation || !bytes.Equal(after.Change.Plan, before.Change.Plan) {
		t.Fatalf("status changed the decision: %v", err)
	}
	if _, err = os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status created a missing root: %v", err)
	}
}

func TestGatewayIdentityDoesNotHideAnotherFailure(t *testing.T) {
	for _, tc := range []struct {
		err     error
		gateway string
	}{
		{gateway.RootChangedError{}, ""},
		{errors.Join(gateway.RootChangedError{}, os.ErrPermission), "additional_failure"},
	} {
		r := Report{Next: "delegate upgrade"}
		r.checkIdentity(tc.err)
		if r.Reason != "native_context_changed" || r.Next != "stop_and_report" || r.Gateway != tc.gateway {
			t.Fatalf("misleading recovery action: %+v", r)
		}
	}
}

func TestJoinedCloseFailureCannotAuthorizeStops(t *testing.T) {
	out := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending}
	out.Report.Phase = infraupgrade.UpgradeDraining
	if !busy(out, errors.Join(rootcontrol.ErrPending, nil)) {
		t.Fatal("lost clean progress")
	}
	if busy(out, errors.Join(rootcontrol.ErrPending, os.ErrPermission)) {
		t.Fatal("storage fault permitted cancellation")
	}
}

func TestSchedulerHandoffRequiresExactParticipantAndTarget(t *testing.T) {
	c := interrupted(t, activation.Granted)
	exe := filepath.Join(c.Target, "delegate")
	root := c.Roots[0]
	if _, err := SchedulerHandoff(root, c.Operation, exe); !errors.Is(err, activation.ErrConflict) {
		t.Fatalf("handoff before activation: %v", err)
	}
	epoch := strings.Repeat("a", 32)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if err := o.load(l.Snapshot().Change); err != nil {
			return err
		}
		s := &o.plan.Participants[0].Services.Scheduler
		s.Active, s.Epoch = true, epoch
		s.RetentionSource, s.RetentionOlderThan = hostretention.Saved, "30d"
		return o.save(activation.Resuming)
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := SchedulerHandoff(root, c.Operation, exe)
	if err != nil || s.Epoch != epoch || s.RetentionSource != hostretention.Saved || s.RetentionOlderThan != "30d" {
		t.Fatalf("missing authorized scheduler %+v %v", s, err)
	}
	for _, candidate := range [][3]string{
		{c.Roots[1], c.Operation, exe},
		{root, "upgrade-v1:" + strings.Repeat("b", 32), exe},
		{root, c.Operation, filepath.Join(c.Installation.Bin, "delegate")},
	} {
		if _, err = SchedulerHandoff(candidate[0], candidate[1], candidate[2]); !errors.Is(err, activation.ErrConflict) {
			t.Fatal("accepted a mismatched scheduler handoff")
		}
	}
}

func TestLoginAfterAbortPreservesSchedulerRetentionForPreviousExecutable(t *testing.T) {
	c := interrupted(t, activation.Preparing)
	previous := filepath.Join(c.Installation.Bin, "delegate")
	target := filepath.Join(c.Target, "delegate")
	// Both hosts requested the same age. Only the first reported a saved
	// policy. The other supplied the legacy age-only snapshot.
	hosts := []schedulerhost.Snapshot{
		{Active: true, Epoch: strings.Repeat("c", 32), Executable: previous, RetentionSource: hostretention.Saved, RetentionOlderThan: "30d"},
		{Active: true, Epoch: strings.Repeat("d", 32), Executable: previous, RetentionOlderThan: "30d"},
	}
	interruptSchedulerRestore(t, c, hosts)
	for _, exe := range []string{previous, target} {
		if _, err := SchedulerHandoff(c.Roots[0], c.Operation, exe); !errors.Is(err, activation.ErrConflict) {
			t.Fatalf("early handoff to %q: %v", exe, err)
		}
	}
	// Login must release the owners first. No host journal exists, so it
	// cannot prove recovery and must retain the actual returning plan.
	rt := Runtime{Services: services.Runtime{Registry: predicate.Default()}, Login: Recovery{Hosts: unexpectedLaunch(t)}}
	rt.Login.Disarm = func(context.Context, string, string) error {
		t.Fatal("disarmed before scheduler recovery")
		return nil
	}
	report, err := rt.Run(t.Context(), Request{Login: c.Operation, LoginTarget: c.Target})
	if !errors.Is(err, protocol.ErrIdentity) || !slices.Contains(diagnostic.Codes(err), diagnostic.SchedulerResume) || report.Phase != activation.Returning {
		t.Fatalf("lost pending scheduler recovery: %+v %v", report, err)
	}
	for i, want := range hosts {
		got, err := SchedulerHandoff(c.Roots[i], c.Operation, previous)
		if err != nil || got != want {
			t.Fatalf("changed scheduler %d on return: got %+v, want %+v, err %v", i, got, want, err)
		}
		if _, err = SchedulerHandoff(c.Roots[i], c.Operation, target); !errors.Is(err, activation.ErrConflict) {
			t.Fatalf("authorized unactivated candidate for scheduler %d: %v", i, err)
		}
	}
}

func interruptSchedulerRestore(t *testing.T, c activation.Change, hosts []schedulerhost.Snapshot) {
	t.Helper()
	for _, root := range c.Roots {
		newRootToken(t, root)
	}
	failure := errors.New("preparation interrupted")
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if err := o.load(l.Snapshot().Change); err != nil {
			return err
		}
		for i, h := range hosts {
			o.plan.Participants[i].Services.Scheduler = h
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		return o.abort(ctx, failure)
	})
	if !errors.Is(err, failure) || !errors.Is(err, context.Canceled) {
		t.Fatalf("abort did not stop before releasing owners: %v", err)
	}
	state, err := activation.Read()
	if err != nil || state.Change == nil || state.Change.Operation != c.Operation || state.Change.Phase != activation.Restoring {
		t.Fatalf("missing interrupted restoration: %+v %v", state.Change, err)
	}
}

func TestLoginRechecksPreviouslyRestoredParticipants(t *testing.T) {
	c := interrupted(t, activation.Preparing)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if err := o.load(l.Snapshot().Change); err != nil {
			return err
		}
		if err := o.save(activation.Restoring); err != nil {
			return err
		}
		o.plan.Participants[0].Restored = true
		o.plan.Participants[0].Services.Scheduler.Active = true
		return o.save(activation.Returning)
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := Runtime{Login: Recovery{Hosts: unexpectedLaunch(t)}}
	rt.Login.Disarm = func(context.Context, string, string) error {
		t.Fatal("disarmed before verifying missing host")
		return nil
	}
	report, err := rt.Run(t.Context(), Request{Login: c.Operation})
	if err == nil || report.Scheduler == "checked" || report.State == "restored" {
		t.Fatalf("missing scheduler reported healthy: %+v %v", report, err)
	}
	state, err := activation.Read()
	if err != nil || state.Change == nil || state.Change.Operation != c.Operation {
		t.Fatalf("lost recovery %v %v", state, err)
	}
}

func TestOnlyUnstartedExactOfferMayBeWithdrawn(t *testing.T) {
	for _, phase := range []activation.Phase{activation.Offered, activation.Preparing, activation.Granted} {
		t.Run(string(phase), func(t *testing.T) {
			checkDiscard(t, phase)
		})
	}
}

func requireDiscardConflict(t *testing.T, err error, code diagnostic.Code) {
	t.Helper()
	if !errors.Is(err, activation.ErrConflict) || !slices.Contains(diagnostic.Codes(err), code) {
		t.Fatalf("expected discard conflict %s, got %v", code, err)
	}
}

func checkDiscard(t *testing.T, phase activation.Phase) {
	t.Helper()
	c := interrupted(t, phase)
	_, mismatch := DiscardOffer(t.Context(), "upgrade-v1:"+strings.Repeat("b", 32))
	requireDiscardConflict(t, mismatch, "upgrade_offer_mismatch")
	if phase == activation.Offered {
		status, err := (Runtime{}).Run(t.Context(), Request{Installation: c.Installation})
		if err == nil || status.Reason != "offer_release_missing" || status.Next != "delegate upgrade --discard-offer "+c.Operation {
			t.Fatalf("lost missing release guidance: %+v %v", status, err)
		}
	}
	report, err := DiscardOffer(t.Context(), c.Operation)
	if phase == activation.Offered {
		if err != nil || report.State != "withdrawn" {
			t.Fatalf("failed to release offer: %+v %v", report, err)
		}
		assertCleared(t)
		return
	}
	requireDiscardConflict(t, err, "upgrade_discard_unavailable")
	s, err := activation.Read()
	if err != nil || s.Change == nil || s.Change.Operation != c.Operation || s.Change.Phase != phase {
		t.Fatalf("wrong operation affected: %+v %v", s, err)
	}
}

func TestPromptUsesCurrentServiceStateBeforeArming(t *testing.T) {
	c := interrupted(t, activation.Offered)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		state := l.Snapshot()
		state.Bindings = []activation.Binding{{Installation: c.Installation, Root: c.Roots[0]}}
		if err := l.Save(state); err != nil {
			return err
		}
		o := operation{lease: l, request: Request{Installation: c.Installation, Root: c.Roots[1]}}
		if err := o.load(state.Change); err != nil {
			return err
		}
		// A foreground profile was present when the offer was made. It is
		// now absent. Never persist the stale restart request on approval.
		o.plan.Participants[0].Services.Gateways = []gateway.Snapshot{{Profile: filepath.Join(c.Roots[0], "gateway"), Active: true}}
		o.plan.Policy = policy.Ask
		o.runtime.Prompt.Input = strings.NewReader("cancel\n")
		o.runtime.Prompt.Output = io.Discard
		o.runtime.Login.Check = func(context.Context, string) error { return errors.New("stale manual session") }
		o.runtime.Login.Arm = func(context.Context, string, string) error { return nil }
		if err := o.start(t.Context()); err != nil {
			return err
		}
		var saved operation
		if err := saved.load(l.Snapshot().Change); err != nil {
			return err
		}
		if saved.change.Phase != activation.Preparing || !saved.plan.Confirm || saved.plan.Policy != policy.Cancel || len(saved.plan.Participants[0].Services.Gateways) != 0 {
			t.Error("approval lost its task decision or retained stale service intent")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func newRootToken(t *testing.T, path string) string {
	t.Helper()
	store, err := taskdir.InitStore(path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.RootTokenContext(t.Context())
	if err = errors.Join(err, store.Close()); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestGrantRetainsFenceOnRootIdentityChange(t *testing.T) {
	c := interrupted(t, activation.Granted)
	root := c.Roots[0]
	token := newRootToken(t, root)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if loadErr := o.load(l.Snapshot().Change); loadErr != nil {
			return loadErr
		}
		o.plan.Participants[0].Subject.Token = token
		return o.save(activation.Granted)
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	rt := Runtime{Owners: rootcontrol.Runtime{Registry: predicate.Default()}}
	if r, check := rt.Status(t.Context(), state); check != nil || r.Next != "delegate upgrade" {
		t.Fatalf("valid pending operation blocked: %+v %v", r, check)
	}
	if err = os.Rename(root, root+"-original"); err != nil {
		t.Fatal(err)
	}
	if newRootToken(t, root) == token {
		t.Fatal("fixture retained original identity")
	}
	r, check := rt.Status(t.Context(), state)
	if check == nil || r.Next != "stop_and_report" || r.Reason != "installation_root_changed" || r.Operation != c.Operation {
		t.Fatalf("root replacement invited retry: %+v %v", r, check)
	}
	after, err := activation.Read()
	if err != nil || !after.ForRoot(root).Paused() || !bytes.Equal(after.Change.Plan, state.Change.Plan) {
		t.Fatal("status altered the grant")
	}
}

func TestOfferChecksRegisteredProfilesWithoutSavingRestartIntent(t *testing.T) {
	c := interrupted(t, activation.Offered)
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	var rt Runtime
	if r, e := rt.Status(t.Context(), state); e != nil || r.Next != "delegate upgrade" {
		t.Fatalf("ordinary offer: %+v %v", r, e)
	}
	profile := filepath.Join(filepath.Dir(c.Roots[0]), "missing-profile")
	if err = activation.WithLease(t.Context(), func(l *activation.Lease) error {
		current := l.Snapshot()
		current.Bindings = []activation.Binding{{Root: c.Roots[0], Installation: c.Installation, Profiles: []string{profile}}}
		return l.Save(current)
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	r, check := rt.Status(t.Context(), saved)
	if check == nil || r.Next != "inspect_same_profile" || r.Reason != "gateway_source_unverified" || r.Phase != activation.Offered {
		t.Fatalf("missing registered profile invited retry: %+v %v", r, check)
	}
	after, err := activation.Read()
	if err != nil || after.Change == nil || !bytes.Equal(after.Change.Plan, state.Change.Plan) {
		t.Fatal("offer captured service intent during status")
	}
	if _, err = os.Lstat(profile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created profile: %v", err)
	}
}

func TestReplayRequiresOriginalSupervisorRoot(t *testing.T) {
	for _, phase := range []activation.Phase{activation.Preparing, activation.Granted, activation.Restoring, activation.Resuming, activation.Returning} {
		t.Run(string(phase), func(t *testing.T) { replayChangedRoot(t, phase) })
	}
}

func interruptedWithReplacement(t *testing.T, phase activation.Phase, missingProfile bool) activation.Change {
	t.Helper()
	c := interrupted(t, activation.Preparing)
	root := c.Roots[0]
	token := newRootToken(t, root)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if loadErr := o.load(l.Snapshot().Change); loadErr != nil {
			return loadErr
		}
		if missingProfile {
			second := c.Roots[1]
			o.plan.Participants[1].Services.Gateways = []gateway.Snapshot{{Root: second, Profile: filepath.Join(second, "missing")}}
		}
		p := &o.plan.Participants[0]
		p.Subject.Token = token
		p.Begun = true
		p.Ready = phase == activation.Resuming || phase == activation.Granted
		if phase == activation.Resuming || phase == activation.Returning {
			previous := activation.Granted
			if phase == activation.Returning {
				previous = activation.Restoring
			}
			if saveErr := o.save(previous); saveErr != nil {
				return saveErr
			}
		}
		return o.save(phase)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(root, root+"-original"); err != nil {
		t.Fatal(err)
	}
	if newRootToken(t, root) == token {
		t.Fatal("replacement retained identity")
	}
	return c
}

func replayChangedRoot(t *testing.T, phase activation.Phase) {
	t.Helper()
	c := interruptedWithReplacement(t, phase, false)
	before, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	rt := Runtime{Owners: rootcontrol.Runtime{Registry: predicate.Default()}, Login: Recovery{Hosts: unexpectedLaunch(t)}}
	rt.Login.Disarm = func(context.Context, string, string) error { return errors.New("disarmed refused operation") }
	q := Request{Installation: c.Installation, Login: c.Operation, LoginTarget: c.Target}
	got, runErr := rt.Run(t.Context(), q)
	after, err := activation.Read()
	if err != nil || after.Change == nil || after.Change.Operation != c.Operation || after.Change.Phase != phase ||
		!bytes.Equal(before.Change.Plan, after.Change.Plan) || !errors.Is(runErr, rootcontrol.ErrRootChanged) || got.Next != "stop_and_report" {
		t.Fatalf("replay advanced or obscured changed root: %+v %v %v", got, runErr, err)
	}
	if phase == activation.Resuming || phase == activation.Returning {
		replayOriginalRoot(t, rt, q, *before.Change)
	}
}

func replayOriginalRoot(t *testing.T, rt Runtime, q Request, pending activation.Change) {
	t.Helper()
	root, phase := pending.Roots[0], pending.Phase
	if err := os.Rename(root, root+"-replacement"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root+"-original", root); err != nil {
		t.Fatal(err)
	}
	disarmed := false
	rt.Login.Disarm = func(context.Context, string, string) error { disarmed = true; return nil }
	got, runErr := rt.Run(t.Context(), q)
	if !disarmed || phase == activation.Resuming && (runErr != nil || got.State != "ready") ||
		phase == activation.Returning && (!errors.Is(runErr, ErrRestored) || got.State != "restored") {
		t.Fatalf("original identity did not recover: %+v %v", got, runErr)
	}
}

func TestRootMismatchPreservesIndependentGatewayFailure(t *testing.T) {
	interruptedWithReplacement(t, activation.Resuming, true)
	s, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	rt := Runtime{Owners: rootcontrol.Runtime{Registry: predicate.Default()}}
	got, check := rt.Status(t.Context(), s)
	if !errors.Is(check, rootcontrol.ErrRootChanged) || got.Next != "stop_and_report" || got.Reason != "installation_root_changed" || got.Gateway != "additional_failure" {
		t.Fatalf("lost mixed failure: %+v %v", got, check)
	}
}

func TestStatusPreservesLastSupervisorRefusal(t *testing.T) {
	for _, tc := range []struct {
		reason, next string
	}{
		{"predecessor_boot_changed", "stop_and_report"},
		{"owner_refresh_successor_start_accepted", "stop_and_report"},
		{"", "delegate upgrade"},
	} {
		t.Run(tc.next+"/"+tc.reason, func(t *testing.T) {
			c := interrupted(t, activation.Granted)
			if err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
				o := operation{lease: l}
				if err := o.load(l.Snapshot().Change); err != nil {
					return err
				}
				o.plan.Failure = tc.reason
				return o.save(activation.Granted)
			}); err != nil {
				t.Fatal(err)
			}
			s, err := activation.Read()
			if err != nil {
				t.Fatal(err)
			}
			r, err := (Runtime{}).Status(t.Context(), s)
			if err != nil || r.Operation != c.Operation || r.Reason != tc.reason || r.Next != tc.next || r.State != "pending" {
				t.Fatalf("wrong recovery guidance: %+v %v", r, err)
			}
			after, err := activation.Read()
			if err != nil || after.Change == nil || !bytes.Equal(after.Change.Plan, s.Change.Plan) {
				t.Fatal("passive inspection changed plan")
			}
		})
	}
}

func TestFailedRefusalSaveWarnsEvenWhenLaterStatusHasNoReason(t *testing.T) {
	c := interrupted(t, activation.Preparing)
	report := abortWithoutWritableDirectory(t)
	wire, err := json.Marshal(report)
	if err != nil || !bytes.Contains(wire, []byte(`"refusal_save_unconfirmed":true`)) ||
		report.Reason != "predecessor_boot_changed" || report.Next != "stop_and_report" || report.Operation != c.Operation {
		t.Fatalf("lost warning on refused recovery: %s %v", wire, err)
	}
	state, err := activation.Read()
	if err != nil || state.Change == nil || state.Change.Phase != activation.Preparing {
		t.Fatalf("prior operation changed: %+v %v", state.Change, err)
	}
	status, err := (Runtime{}).Status(t.Context(), state)
	if err != nil || status.Operation != c.Operation || status.Reason != "" {
		t.Fatalf("passive read invented a refusal: %+v %v", status, err)
	}
}

func abortWithoutWritableDirectory(t *testing.T) Report {
	t.Helper()
	dir, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	failure := errors.New("supervisor refused")
	err = activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if loadErr := o.load(l.Snapshot().Change); loadErr != nil {
			return loadErr
		}
		o.report.Reason = "predecessor_boot_changed"
		if moveErr := os.Rename(dir, dir+"-aside"); moveErr != nil {
			return moveErr
		}
		abortErr := o.abort(t.Context(), failure)
		report = o.summary()
		if restoreErr := os.Rename(dir+"-aside", dir); restoreErr != nil {
			t.Fatal(restoreErr)
		}
		return abortErr
	})
	if !errors.Is(err, failure) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wanted refusal and publication failure: %v", err)
	}
	return report
}

func TestInvalidSavedPlanDoesNotProjectUncheckedFields(t *testing.T) {
	c := interrupted(t, activation.Offered)
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		state := l.Snapshot()
		var invalid plan
		if err := json.Unmarshal(state.Change.Plan, &invalid); err != nil {
			return err
		}
		invalid.Version = "PRIVATE"
		data, err := json.Marshal(invalid)
		if err != nil {
			return err
		}
		state.Change.Plan = data
		return l.Save(state)
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	check := func(report Report, err error) {
		t.Helper()
		if !errors.Is(err, activation.ErrInvalid) || !slices.Contains(diagnostic.Codes(err), "upgrade_plan_invalid") || report.Reason != "" || report.Version != "" {
			t.Errorf("invalid plan leaked into report or lost diagnosis: %+v, %v", report, err)
		}
	}
	runtime := Runtime{}
	check(runtime.Status(t.Context(), state))
	check(runtime.Run(t.Context(), Request{Installation: c.Installation}))
}

func changedOffer(t *testing.T, change func(*plan)) (activation.State, plan) {
	t.Helper()
	interrupted(t, activation.Offered)
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	var saved plan
	if err = json.Unmarshal(state.Change.Plan, &saved); err != nil {
		t.Fatal(err)
	}
	change(&saved)
	state.Change.Plan, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	return state, saved
}

func TestSavedPlanDiagnosticsTrustOnlyValidatedFields(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   diagnostic.Code
		change func(*plan)
	}{
		{"old version", "upgrade_plan_invalid", func(p *plan) { p.OldVersion = "PRIVATE" }},
		{"failure", "upgrade_plan_invalid", func(p *plan) { p.Failure = "PRIVATE" }},
		{"requested", "upgrade_plan_invalid", func(p *plan) { p.Participants[0].Requested = []string{"PRIVATE"} }},
		{"participant", "upgrade_participants_mismatch", func(p *plan) { p.Participants = p.Participants[1:] }},
		{"reordered roots", "upgrade_participants_mismatch", func(p *plan) { slices.Reverse(p.Participants) }},
		{"valid prior diagnostics", "", func(p *plan) {
			p.Failure = "future_reason_2"
			p.Participants[0].Requested = []string{strings.Repeat("c", 32)}
		}},
		{"prior prerelease", "", func(p *plan) { p.OldVersion = "0.14.1-rc.1" }},
		{"first install", "", func(p *plan) { p.OldVersion = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, saved := changedOffer(t, tc.change)
			got, err := (Runtime{}).Status(t.Context(), state)
			if tc.code == "" {
				if err != nil || got.Active != saved.OldVersion || got.Reason != saved.Failure || !slices.Equal(got.Requested, saved.Participants[0].Requested) {
					t.Fatalf("valid prior version rejected: %+v %v", got, err)
				}
				return
			}
			if !errors.Is(err, activation.ErrInvalid) || !slices.Contains(diagnostic.Codes(err), tc.code) || got.Active != "" || got.Reason != "" || len(got.Requested) != 0 {
				t.Errorf("unvalidated plan fields or missing %s: %+v, %v", tc.code, got, err)
			}
		})
	}
}

func TestInvalidDestinationIsNotTargetMismatch(t *testing.T) {
	c := interrupted(t, activation.Offered)
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	state.Change.Installation.Source = filepath.Join(c.Installation.Bin, "other")
	_, err = (Runtime{}).Status(t.Context(), state)
	if !errors.Is(err, activation.ErrInvalid) || !slices.Contains(diagnostic.Codes(err), "installation_destination_invalid") {
		t.Errorf("wrong destination diagnosis: %v", err)
	}
}
