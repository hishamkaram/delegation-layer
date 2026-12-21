package scopeenv

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestWithoutProcessScopeMarkerOwnsExactKeyRemoval(t *testing.T) {
	input := []string{"PROVIDER=" + string([]byte{0xff}), Key + "=A", Key + "=duplicate", Key, Key + "_NEAR=keep", "OTHER=" + Key}
	before := slices.Clone(input)
	got := WithoutMarker(input)
	expected := []string{before[0], before[4], before[5]}
	if !slices.Equal(got, expected) {
		t.Fatal("scope removal changed other keys or retained reserved key")
	}
	got[0] = "changed"
	if !slices.Equal(input, before) {
		t.Fatal("scope removal aliases caller")
	}
	if WithoutMarker(nil) != nil {
		t.Fatal("nil changed to explicit empty")
	}
	empty := WithoutMarker([]string{})
	if empty == nil || len(empty) != 0 {
		t.Fatal("explicit empty changed to inherited nil")
	}
}

func TestConfigureProcessScopeEnvironmentReplacesReservedMarker(t *testing.T) {
	cmd := &exec.Cmd{Env: []string{"PROVIDER=keep", Key + "=old", Key + "=duplicate"}}
	if err := Configure(cmd, "new"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Env, []string{"PROVIDER=keep", Key + "=new"}) {
		t.Fatal("configuration retained stale markers")
	}
	empty := &exec.Cmd{Env: []string{}}
	if err := Configure(empty, "new"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(empty.Env, []string{Key + "=new"}) {
		t.Fatal("explicit empty inherited ambient environment")
	}
}

func TestConfigureProcessScopeEnvironmentPreservesInheritanceAndRefusal(t *testing.T) {
	if err := Configure(nil, "new"); !errors.Is(err, scopeerr.ErrInvalidRef) {
		t.Fatalf("nil command: %v", err)
	}
	cmd := &exec.Cmd{}
	expected := append(WithoutMarker(os.Environ()), Key+"=new")
	if err := Configure(cmd, "new"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Env, expected) {
		t.Fatal("nil environment stopped inheriting selected ambient values")
	}
	before := slices.Clone(cmd.Env)
	if err := Configure(cmd, "bad=value"); !errors.Is(err, scopeerr.ErrInvalidRef) || !slices.Equal(cmd.Env, before) {
		t.Fatalf("invalid marker changed environment: %v", err)
	}
}
