package gitenv

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestGitEnvironmentReservesNoninteractiveOptionalLockFreeCommands(t *testing.T) {
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	index := filepath.Join(gitfixture.Directory(t), "private-index")
	environment, err := Build(os.Environ(), map[string]string{"GIT_INDEX_FILE": index})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_INDEX_FILE=" + index} {
		if count := gitfixture.CountEntry(environment, want); count != 1 {
			// Report only the expected entry and counts; the inherited
			// environment may carry secrets and is never printed.
			t.Fatalf("environment has %d copies of %s among %d entries, want 1", count, want, len(environment))
		}
	}
	for _, inherited := range []string{"GIT_TERMINAL_PROMPT=1", "GIT_OPTIONAL_LOCKS=1"} {
		if gitfixture.CountEntry(environment, inherited) != 0 {
			t.Fatalf("inherited %s survived the owned Git environment", inherited)
		}
	}
	for _, key := range []string{"GIT_TERMINAL_PROMPT", "GIT_OPTIONAL_LOCKS"} {
		if _, err = Build(os.Environ(), map[string]string{key: "1"}); !errors.Is(err, gitrepo.ErrInvalidGitContext) {
			t.Fatalf("override of reserved %s error = %v", key, err)
		}
	}
}
