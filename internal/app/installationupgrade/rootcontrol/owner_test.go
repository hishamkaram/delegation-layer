package rootcontrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentrouting"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
)

// requireEmptyRoot inspects and opens a directory that holds no store yet.
func requireEmptyRoot(t *testing.T, path string) Subject {
	t.Helper()
	subject, err := Runtime{}.Inspect(t.Context(), path, "")
	if err != nil || subject.Path != path || subject.Token != "" {
		t.Fatalf("fresh root %v: %v", subject, err)
	}
	if store, openErr := (Runtime{}).Open(t.Context(), subject); openErr != nil || store != nil {
		t.Fatalf("empty root after capture: %v", openErr)
	}
	return subject
}

func TestEmptyRootDoesNotHideDamagedState(t *testing.T) {
	r := Runtime{}
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	requireEmptyRoot(t, path)
	// A file that Finder left does not make the directory a damaged state root.
	if err = os.WriteFile(filepath.Join(path, ".DS_Store"), []byte("stray"), 0o644); err != nil {
		t.Fatal(err)
	}
	subject := requireEmptyRoot(t, path)
	if err := os.WriteFile(filepath.Join(path, "unknown"), []byte("retained"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Inspect(t.Context(), path, ""); err == nil {
		t.Fatal("partial store passed preflight")
	}
	if _, err := r.Open(t.Context(), subject); err == nil {
		t.Fatal("changed root accepted")
	}
}

type preflightRoute struct {
	*componentrouting.Route
	steps    []infraupgrade.UpgradeAction
	probeErr error
}

func (r *preflightRoute) UpgradeOwn(_ context.Context, _ *taskdir.Store, _ infralaunch.LaunchContext, req infraupgrade.UpgradeRequest, _ bool) (infraupgrade.UpgradeOutcome, error) {
	r.steps = append(r.steps, req.Action)
	pending := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending}}
	switch len(r.steps) {
	case 1:
		return pending, r.probeErr
	case 2:
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}, nil
	case 3:
		// A pending action is not permission to issue Begin again.
		return pending, nil
	default:
		return infraupgrade.UpgradeOutcome{}, os.ErrInvalid
	}
}

func TestBeginWaitsOnlyForCleanPassivePreflight(t *testing.T) {
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(owner.Base(), "bundle")
	client := filepath.Join(dir, "pueue")
	daemon := filepath.Join(dir, "pueued")
	probeprogram.Pair(t, store.RootID, client, daemon)
	setup, stop := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer stop()
	if _, err = owner.BindPrivate(setup, client, daemon, pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}); err != nil {
		t.Fatal(err)
	}
	token, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Subject: Subject{Path: store.Root, Token: token}, Action: infraupgrade.UpgradeBegin, Operation: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	for _, tc := range []struct {
		name     string
		probeErr error
		wantErr  error
		want     []infraupgrade.UpgradeAction
	}{
		{"published before ready", nil, ErrPending, []infraupgrade.UpgradeAction{infraupgrade.UpgradeStatus, infraupgrade.UpgradeStatus, infraupgrade.UpgradeBegin}},
		{"pending with fault", os.ErrPermission, os.ErrPermission, []infraupgrade.UpgradeAction{infraupgrade.UpgradeStatus}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := &preflightRoute{probeErr: tc.probeErr}
			r := Runtime{Registry: predicate.Default(), Control: func(string, string) supervisorcontrol.ControlRuntime {
				return supervisorcontrol.ControlRuntime{Routing: route, Lookup: installation.ExecutableLookup{InitialExecutable: client}}
			}}
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			_, err := r.Apply(ctx, request)
			if !errors.Is(err, tc.wantErr) || !slices.Equal(route.steps, tc.want) {
				t.Fatalf("supervisor actions %v, error %v, want %v and %v", route.steps, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestAbandonRetryLimitedToMatchingPendingDrain(t *testing.T) {
	req := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeAbandon, OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	out := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, ReasonCode: "abandonment_pending"}
	out.Report.OperationID = req.OperationID
	out.Report.Phase = infraupgrade.UpgradeDraining
	if !canAdvance(req, out) {
		t.Fatal("matching pending drain cannot progress")
	}
	out.ReasonCode = "uncertain_start"
	if canAdvance(req, out) {
		t.Fatal("retried uncertain start")
	}
	out.ReasonCode = ""
	out.Report.OperationID = ""
	if canAdvance(req, out) {
		t.Fatal("retried absent operation")
	}
	out.Report.OperationID = req.OperationID
	out.Report.Phase = infraupgrade.UpgradeAuthorized
	if canAdvance(req, out) {
		t.Fatal("retried granted operation")
	}
}

func TestCompletionRefusesChangedDeviceBeforeSupervisorControl(t *testing.T) {
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(owner.Base(), "bundle")
	client, daemon := filepath.Join(dir, "pueue"), filepath.Join(dir, "pueued")
	probeprogram.Pair(t, store.RootID, client, daemon)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if _, err = owner.BindPrivate(ctx, client, daemon, pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}); err != nil {
		t.Fatal(err)
	}
	r := Runtime{Registry: predicate.Default()}
	subject, err := r.Inspect(ctx, store.Root, dir)
	if err != nil || subject.Token == "" {
		t.Fatalf("missing supervisor binding: %v", err)
	}
	if err = r.Check(ctx, subject); err != nil {
		t.Fatal(err)
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	subject.Token, err = rootbinding.ConnectorRootToken(pin.RootID(), rootbinding.RootContextCoordinates{Device: pin.Device() + 1, Inode: pin.Inode()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Apply(ctx, Request{Subject: subject, Action: infraupgrade.UpgradeComplete, Operation: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	if !errors.Is(err, ErrMismatch) || !prooferr.DecisionIs(err, ErrRootChanged) || !prooferr.DecisionIs(r.Check(ctx, subject), ErrRootChanged) {
		t.Fatalf("lost root identity refusal: %v", err)
	}
}

func TestCompletionWaitsOnlyForSameMigratingPredecessor(t *testing.T) {
	req := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	out := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, ReasonCode: "predecessor_wait_pending"}
	out.Report.OperationID = req.OperationID
	out.Report.Phase = infraupgrade.UpgradeMigrating
	if !canAdvance(req, out) {
		t.Error("abandoned a clean pending Wait for the requested migration")
	}
	out.Report.Phase = infraupgrade.UpgradeDraining
	if canAdvance(req, out) {
		t.Error("retried a drain")
	}
	out.Report.Phase = infraupgrade.UpgradeMigrating
	out.Report.OperationID = ""
	if canAdvance(req, out) {
		t.Error("retried without an operation")
	}
	out.Report.OperationID = req.OperationID
	out.ReasonCode = "predecessor_wait_closed"
	if canAdvance(req, out) {
		t.Error("retried an exhausted Start")
	}
}
