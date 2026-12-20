package worktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
)

func TestOpenCodeWorktreeResolverHonorsWorktreeConfigEnablement(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configuredWorktree, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core]\n\tworktree = "+configuredWorktree+"\n")
	if writeErr := os.WriteFile(filepath.Join(checkout, ".git", "config.worktree"), []byte("[core]\n\tworktree = "+checkout+"\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	resolved, err := Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != configuredWorktree {
		t.Fatalf("disabled worktreeConfig resolved=%q want=%q", resolved, configuredWorktree)
	}
	if writeErr := os.WriteFile(filepath.Join(checkout, ".git", "config"), []byte("[core]\n\tworktree = "+configuredWorktree+"\n[extensions]\n\tworktreeConfig = true\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	resolved, err = Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != checkout {
		t.Fatalf("enabled worktreeConfig resolved=%q want=%q", resolved, checkout)
	}
}

func TestOpenCodeWorktreeResolverParsesCommentedSections(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configuredWorktree, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core] # native comment\n\tworktree = "+configuredWorktree+"\n")
	resolved, err := Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != configuredWorktree {
		t.Fatalf("commented core section resolved=%q want=%q", resolved, configuredWorktree)
	}
}

func TestOpenCodeWorktreeResolverParsesUnspacedGitComments(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configuredWorktree, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core]\n\tworktree = "+configuredWorktree+"# trailing comment\n")
	resolved, err := Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != configuredWorktree {
		t.Fatalf("unspaced Git comment resolved=%q want=%q", resolved, configuredWorktree)
	}
}

func TestOpenCodeWorktreeResolverAcceptsValuelessGitBooleans(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core]\n\tlogallrefupdates\n[extensions]\n\tworktreeConfig\n")
	if writeErr := os.WriteFile(filepath.Join(checkout, ".git", "config.worktree"), []byte("[core]\n\tworktree = "+checkout+"\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	resolved, err := Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != checkout {
		t.Fatalf("valueless Git booleans resolved=%q want=%q", resolved, checkout)
	}
}
