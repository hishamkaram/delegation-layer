package worktrees

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func parseWorktreeRegistrations(data []byte) ([]worktreeInventoryEntry, error) {
	return Parse(bytes.NewReader(data))
}

func TestParseWorktreeRegistrationsRejectsUnterminatedNULOutput(t *testing.T) {
	if _, err := parseWorktreeRegistrations([]byte("worktree /missing")); err == nil {
		t.Fatal("unterminated worktree output was accepted")
	}
}

// Git's stable porcelain contract permits both a bare lock attribute and a
// reason. With -z the reason can contain literal newlines.
// https://git-scm.com/docs/git-worktree#_porcelain_format
func TestWorkspaceRegistrationAcceptsNativeLockReasons(t *testing.T) {
	path, pathErr := filepath.EvalSymlinks(t.TempDir())
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	for _, lock := range []string{"locked", "locked added with --lock", "locked reason\nwith newline"} {
		t.Run(lock, func(t *testing.T) {
			data := []byte("worktree " + path + "\x00HEAD " + strings.Repeat("a", 40) + "\x00detached\x00" + lock + "\x00\x00")
			registrations, err := parseWorktreeRegistrations(data)
			if err != nil {
				t.Fatal(err)
			}
			registration, found, matchErr := Match(registrations, path)
			if matchErr != nil || !found || !registration.locked {
				t.Fatalf("native Git lock attribute was ignored: %q", lock)
			}
		})
	}
}

func TestWorktreeInventoryPreservesAliasesAndDuplicateTargetRows(t *testing.T) {
	target := gitfixture.Directory(t)
	alias := gitfixture.ParentAlias(t, target)
	secondAlias := gitfixture.ParentAlias(t, target)
	cases := []struct {
		name      string
		paths     []string
		ambiguous bool
	}{
		{"single-alias", []string{alias}, false},
		{"repeated-raw-target", []string{target, target}, true},
		{"canonical-and-alias", []string{target, alias}, true},
		{"alias-and-canonical", []string{alias, target}, true},
		{"two-aliases", []string{alias, secondAlias}, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			entries, err := parseWorktreeRegistrations(gitfixture.Inventory(test.paths...))
			if err != nil || len(entries) != len(test.paths) {
				t.Fatalf("inventory discarded native rows: %+v %v", entries, err)
			}
			registration, found, err := Match(entries, target)
			if test.ambiguous {
				if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
					t.Fatalf("duplicate aliases selected an arbitrary registration: %v", err)
				}
			} else if err != nil || !found || !registration.locked {
				t.Fatalf("single valid alias did not resolve: %+v %t %v", registration, found, err)
			}
		})
	}
}

func TestWorktreeInventoryUnresolvedAliasCannotProveTargetIdentity(t *testing.T) {
	target := gitfixture.Directory(t)
	loop := filepath.Join(gitfixture.Directory(t), "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	entries, err := parseWorktreeRegistrations(gitfixture.Inventory(target, loop))
	if err != nil {
		t.Fatalf("lexical parser performed unrelated filesystem resolution: %v", err)
	}
	if _, _, err = Match(entries, target); !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("unresolved possible alias became unique target proof: %v", err)
	}
}

func TestWorktreeInventoryConsumesMalformedSuffixAfterValidTarget(t *testing.T) {
	target := gitfixture.Directory(t)
	data := append(gitfixture.Inventory(target), []byte("worktree /truncated-without-nul")...)
	if _, err := parseWorktreeRegistrations(data); err == nil {
		t.Fatal("parser accepted a valid prefix without consuming the complete inventory")
	}
}
