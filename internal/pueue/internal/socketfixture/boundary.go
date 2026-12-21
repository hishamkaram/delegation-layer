package socketfixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func CompactDarwinRoot(t *testing.T) (string, pathcontext.Context) {
	t.Helper()
	stateRoot, resolution := DarwinRootAtLength(t, 100)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	limit, ok := socketpath.Limit("darwin")
	if !ok || len(filepath.Join(base, "run", "pueue.sock")) <= limit || len(filepath.Join(base, "s")) > limit {
		t.Fatal("Darwin socket boundary fixture does not straddle the native limit")
	}
	return stateRoot, resolution
}

func DarwinRootAtLength(t *testing.T, targetBaseLength int) (string, pathcontext.Context) {
	t.Helper()
	parent := testsupport.CanonicalTemp(t)
	padding := targetBaseLength - len(parent) - 2 - len(privatepath.SupervisorDirectory)
	if padding < 1 {
		t.Fatalf("temporary parent is too long for Darwin boundary fixture: %q", parent)
	}
	stateRoot := filepath.Join(parent, strings.Repeat("s", padding))
	rootfixture.WriteState(t, stateRoot)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if len(base) != targetBaseLength {
		t.Fatalf("private base length = %d, want %d", len(base), targetBaseLength)
	}
	return stateRoot, pathcontext.Context{
		OS:       "darwin",
		Home:     "/Users/delegate-test",
		Username: "delegate-test",
		Cwd:      parent,
	}
}
