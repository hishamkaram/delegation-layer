package generationhistory_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPrivateSupervisorMigrationCompleteRejectsMismatchedDaemonIdentity(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(base), migrationrecord.ForBinding(bindings["A"]))
	complete, err := generationhistory.Complete(root, bindings["B"])
	if err != nil {
		t.Fatal(err)
	}
	if complete {
		t.Fatal("completed generation accepted a daemon identity from its predecessor")
	}
}

func TestPrivateSupervisorMigrationEdgePublishedAllowsPendingRecoveryCleanup(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	generationfixture.Block(t, root, bindings, "recovery alias")

	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var published, complete bool
	err := pueue.WithBootstrapLock(ctx, root, func() error {
		var checkErr error
		published, checkErr = generationhistory.EdgePublishedWithLock(ctx, root, bindings["A"], bindings["B"])
		if checkErr != nil {
			return checkErr
		}
		complete, checkErr = generationhistory.EdgeCompleteWithLock(ctx, root, bindings["A"], bindings["B"])
		return checkErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if !published {
		t.Fatal("durable A-to-B edge was not recognized while recovery cleanup remained")
	}
	if complete {
		t.Fatal("A-to-B edge was reported complete before recovery cleanup")
	}
}

func TestPrivateSupervisorMigrationEdgeCompleteRejectsDifferentSuccessorPath(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	history := migrationrecord.History{
		SchemaVersion: task.SchemaVersion,
		Migrations: []migrationrecord.Record{{
			SchemaVersion: task.SchemaVersion,
			Legacy:        migrationrecord.ForBinding(bindings["A"]),
			Successor:     migrationrecord.ForBinding(bindings["B"]),
			LegacyPID:     101,
			LegacyStopped: true,
		}},
	}
	history.Migrations[0].Successor.Executable += "-different"
	fixturefiles.WriteRecord(t, migrationhistory.Path(base), history)

	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var complete bool
	err := pueue.WithBootstrapLock(ctx, root, func() error {
		var checkErr error
		complete, checkErr = generationhistory.EdgeCompleteWithLock(ctx, root, bindings["A"], bindings["B"])
		return checkErr
	})
	if err != nil || complete {
		t.Fatalf("changed successor path was accepted: complete=%t err=%v", complete, err)
	}
}
