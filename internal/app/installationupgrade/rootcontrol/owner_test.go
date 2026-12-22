package rootcontrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestEmptyRootDoesNotHideDamagedState(t *testing.T) {
	r := Runtime{}
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	subject, err := r.Inspect(t.Context(), path, "")
	if err != nil || subject.Path != path || subject.Token != "" {
		t.Fatalf("fresh root %v: %v", subject, err)
	}
	if s, e := r.Open(t.Context(), subject); e != nil || s != nil {
		t.Fatalf("empty root after capture: %v", e)
	}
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
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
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
