package pueue

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestResolvePrivateSupervisorSuccessorRequiresConnectedPublishedHistory(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		history    [][2]string
		published  string
		unrecorded bool
		wantFound  bool
	}{
		{name: "A to B", history: [][2]string{{"A", "B"}}, published: "B", wantFound: true},
		{name: "A to B to C", history: [][2]string{{"A", "B"}, {"B", "C"}}, published: "C", wantFound: true},
		{name: "reversed B to C then A to B", history: [][2]string{{"B", "C"}, {"A", "B"}}, published: "C"},
		{name: "disconnected A to B and X to C", history: [][2]string{{"A", "B"}, {"X", "C"}}, published: "C"},
		{name: "unrecorded endpoint", history: [][2]string{{"A", "B"}}, published: "B", unrecorded: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			generationfixture.SeedHistory(t, root, bindings, testCase.history, testCase.published)
			saved := bindings["A"]
			if testCase.unrecorded {
				saved.Endpoint = "unix:" + filepath.Join(root, privatepath.SupervisorDirectory, "run", "unrecorded.sock")
			}
			want := supervisorref.SupervisorRef{}
			if testCase.wantFound {
				want = bindings[testCase.published]
			}
			assertPrivateSuccessorTestResolution(t, root, saved, want, testCase.wantFound, nil)
		})
	}
}

func TestResolvePrivateSupervisorSuccessorRetainsIncompletePublication(t *testing.T) {
	for _, blocker := range []string{"migration journal", "identity publication", "recovery alias", "bootstrap journal"} {
		t.Run(blocker, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
			generationfixture.Block(t, root, bindings, blocker)
			if complete, err := generationhistory.Complete(root, bindings["B"]); err != nil || complete {
				t.Fatalf("fixture is not a valid incomplete publication: complete=%t err=%v", complete, err)
			}
			assertPrivateSuccessorTestResolution(t, root, bindings["A"], supervisorref.SupervisorRef{}, false, protocol.ErrPrivateSupervisorMigrationRequired)
		})
	}
}

func TestPrivateSupervisorMigrationEdgeCompleteRequiresExactStoppedSuccessor(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		history        [][2]string
		published      string
		predecessor    string
		successor      string
		want           bool
		wantGuardError bool
	}{
		{name: "exact edge", history: [][2]string{{"A", "B"}}, published: "B", predecessor: "A", successor: "B", want: true},
		{name: "indirect edge", history: [][2]string{{"A", "B"}, {"B", "C"}}, published: "C", predecessor: "A", successor: "C"},
		{name: "unrelated successor", history: [][2]string{{"A", "B"}, {"X", "C"}}, published: "C", predecessor: "A", successor: "C", wantGuardError: true},
		{name: "unrelated predecessor", history: [][2]string{{"A", "B"}}, published: "B", predecessor: "X", successor: "B"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			generationfixture.SeedHistory(t, root, bindings, testCase.history, testCase.published)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			var complete bool
			err := WithBootstrapLock(ctx, root, func() error {
				var checkErr error
				complete, checkErr = generationhistory.EdgeCompleteWithLock(
					ctx,
					root,
					bindings[testCase.predecessor],
					bindings[testCase.successor],
				)
				return checkErr
			})
			if err != nil || complete != testCase.want {
				t.Fatalf("migration edge complete=%t err=%v, want complete=%t", complete, err, testCase.want)
			}
			if testCase.wantGuardError {
				if err = WithBootstrapLock(ctx, root, func() error {
					return publishPrivateSupervisorBindingIfAbsentContext(t.Context(), root, bindings["A"], allowPrivateGenerationForTest{})
				}); !errors.Is(err, protocol.ErrBinding) {
					t.Fatalf("unrelated successor relaxed the predecessor binding guard: %v", err)
				}
			}
		})
	}
}

func TestResolvePrivateSupervisorSuccessorRejectsIncompleteHistory(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		legacyPID     int
		legacyStopped bool
	}{
		{name: "live predecessor", legacyPID: 101},
		{name: "missing predecessor pid", legacyPID: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
			base := filepath.Join(root, privatepath.SupervisorDirectory)
			fixturefiles.WriteRecord(t, migrationhistory.Path(base), migrationrecord.History{
				SchemaVersion: task.SchemaVersion,
				Migrations: []migrationrecord.Record{{
					SchemaVersion: task.SchemaVersion,
					Legacy:        migrationrecord.ForBinding(bindings["A"]),
					Successor:     migrationrecord.ForBinding(bindings["B"]),
					LegacyPID:     testCase.legacyPID,
					LegacyStopped: testCase.legacyStopped,
				}},
			})
			assertPrivateSuccessorTestResolution(t, root, bindings["A"], supervisorref.SupervisorRef{}, false, protocol.ErrBinding)
		})
	}
}

type privateSuccessorTestResolver func(context.Context, string, supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error)

func assertPrivateSuccessorTestResolution(t *testing.T, root string, saved, want supervisorref.SupervisorRef, wantFound bool, wantErr error) {
	t.Helper()
	for _, resolver := range []struct {
		name    string
		resolve privateSuccessorTestResolver
	}{
		{name: "shared lease", resolve: ResolvePrivateSupervisorSuccessor},
		{name: "exclusive owner", resolve: resolvePrivateSuccessorTestWithLock},
	} {
		t.Run(resolver.name, func(t *testing.T) {
			before := fixturefiles.Tree(t, root)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			got, found, err := resolver.resolve(ctx, root, saved)
			if !errors.Is(err, wantErr) || found != wantFound || got != want {
				t.Errorf("wrong successor: found=%t binding=%+v err=%v; want found=%t binding=%+v err=%v", found, got, err, wantFound, want, wantErr)
			}
			if !maps.Equal(before, fixturefiles.Tree(t, root)) {
				t.Fatal("successor resolution changed state-root files")
			}
		})
	}
}

func resolvePrivateSuccessorTestWithLock(ctx context.Context, root string, saved supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
	var current supervisorref.SupervisorRef
	var found bool
	err := WithBootstrapLock(ctx, root, func() error {
		var resolveErr error
		current, found, resolveErr = generationhistory.ResolveWithLock(ctx, root, saved)
		return resolveErr
	})
	return current, found, err
}
