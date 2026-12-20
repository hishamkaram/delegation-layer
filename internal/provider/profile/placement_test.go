package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

type placementPaths struct {
	base, state, work, cache string
}

func newPlacementPaths(t *testing.T) placementPaths {
	t.Helper()
	base, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatalf("CanonicalizePath() error = %v", err)
	}
	paths := placementPaths{base: base, state: filepath.Join(base, "state"), work: filepath.Join(base, "work"), cache: filepath.Join(base, "cache")}
	for _, dir := range []string{paths.state, paths.work, paths.cache} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(%q) error = %v", dir, err)
		}
	}
	return paths
}

func profileFor(directory string, writable ...string) PreparedProfile {
	return PreparedProfile{Plan: execution.Plan{Directory: directory}, WritableRoots: writable}
}

func TestValidateStatePlacementAcceptsDisjointCanonicalTrees(t *testing.T) {
	paths := newPlacementPaths(t)
	if err := profileFor(paths.work, paths.cache).ValidateStatePlacement(paths.state); err != nil {
		t.Fatalf("ValidateStatePlacement() error = %v, want nil", err)
	}
}

func TestValidateStatePlacementChecksWorkspaceBeforeWritableRoots(t *testing.T) {
	paths := newPlacementPaths(t)
	nested := filepath.Join(paths.state, "cache")
	err := profileFor(nested, "relative").ValidateStatePlacement(paths.state)
	want := fmt.Sprintf("%v: state root overlaps provider-writable tree %s", contract.ErrProfileUnavailable, nested)
	if !errors.Is(err, contract.ErrProfileUnavailable) || err.Error() != want {
		t.Fatalf("error = %v, want workspace overlap %q", err, want)
	}
}

func TestValidateStatePlacementRejectsFilesystemAliases(t *testing.T) {
	paths := newPlacementPaths(t)
	alias := filepath.Join(paths.base, "work-alias")
	if err := os.Symlink(paths.work, alias); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	err := profileFor(paths.work, alias).ValidateStatePlacement(paths.state)
	want := fmt.Sprintf("%v: provider writable root is not canonical: %s", contract.ErrProfileUnavailable, alias)
	if !errors.Is(err, contract.ErrProfileUnavailable) || err.Error() != want {
		t.Fatalf("aliased writable root error = %v, want %q", err, want)
	}
	stateAlias := filepath.Join(paths.base, "state-alias")
	if err = os.Symlink(paths.state, stateAlias); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	err = profileFor(paths.work).ValidateStatePlacement(stateAlias)
	want = fmt.Sprintf("%v: state root is not canonical", contract.ErrProfileUnavailable)
	if !errors.Is(err, contract.ErrProfileUnavailable) || err.Error() != want {
		t.Fatalf("aliased state root error = %v, want %q", err, want)
	}
}

func TestValidateStatePlacementRejectsStateInsideOrAboveWritableTree(t *testing.T) {
	paths := newPlacementPaths(t)
	for _, writable := range []string{paths.state, paths.base} {
		err := profileFor(paths.work, writable).ValidateStatePlacement(paths.state)
		want := fmt.Sprintf("%v: state root overlaps provider-writable tree %s", contract.ErrProfileUnavailable, writable)
		if !errors.Is(err, contract.ErrProfileUnavailable) || err.Error() != want {
			t.Errorf("writable %q error = %v, want %q", writable, err, want)
		}
	}
}
