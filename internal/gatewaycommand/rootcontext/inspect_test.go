package rootcontext_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestGatewayRootCreatesOnlyNewFeatureEnabledState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	canonical, observation, err := rootcontext.Inspect(testcontext.Bounded(t), root, predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	if canonical == "" || observation.RootToken == "" {
		t.Fatal("missing Native root identity")
	}
	for _, feature := range []string{"namespace-admission-v1", "namespace-mutation-lease-v1", "workspace-constrained-connector-v1"} {
		if !slices.Contains(observation.Features, feature) {
			t.Fatalf("missing feature %q: %+v", feature, observation)
		}
	}
	_, again, err := rootcontext.Inspect(testcontext.Bounded(t), root, predicate.Default(), true)
	if err != nil || again.RootToken != observation.RootToken {
		t.Fatalf("existing enabled state changed: %+v %v", again, err)
	}
}

func TestGatewayRootNeverUpgradesLegacyOrAdoptsPartialState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = rootcontext.Inspect(testcontext.Bounded(t), root, predicate.Default(), true); !errors.Is(err, rootcontext.ErrOfflineCutoverRequired) {
		t.Fatalf("legacy cutover was automatic: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy root changed: %v", err)
	}
	partial := filepath.Join(t.TempDir(), "partial")
	if err = os.Mkdir(partial, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err = rootcontext.Inspect(testcontext.Bounded(t), partial, predicate.Default(), true); !errors.Is(err, rootcontext.ErrRootExists) {
		t.Fatalf("partial root adopted: %v", err)
	}
	if _, err = os.Stat(filepath.Join(partial, "root.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial root published: %v", err)
	}
}

func TestGatewayRootUsesNormalDefaultResolver(t *testing.T) {
	private := t.TempDir()
	t.Setenv("HOME", private)
	t.Setenv("XDG_CONFIG_HOME", private)
	want, err := config.ResolveDefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := rootcontext.Inspect(testcontext.Bounded(t), "", predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	want, err = config.CanonicalizePath(want)
	if err != nil || got != want {
		t.Fatalf("default resolver diverged: got%q want%q err%v", got, want, err)
	}
}
