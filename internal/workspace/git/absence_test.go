package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	forgetrecord "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refproof"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refstorage"
)

type deleteRefsAbsenceCase struct {
	name        string
	inventory   []byte
	expected    []string
	hidden      []string
	legacy      bool
	refStorage  string
	environment string
	files       map[string]string
	symlinks    map[string]string
	wantErr     []error
	wantVerify  []int
	wantDeletes int
	wantConfig  int
}

func TestDeleteRefsProvesInventoryMissingRefsAbsent(t *testing.T) {
	const prefix = "refs/delegate/root/workspaces/one/"
	listed := gitfixture.RefRecord(prefix+"listed", gitfixture.TreeOID, "tree", "")
	all := []string{prefix + "listed", prefix + "missing-a", prefix + "missing-b"}
	tests := []deleteRefsAbsenceCase{
		{name: "all listed", inventory: listed, expected: []string{prefix + "listed"}, wantDeletes: 1},
		{name: "all missing", expected: all[1:], wantVerify: []int{1, 1}},
		{name: "mixed", inventory: listed, expected: all, wantVerify: []int{1, 1}, wantDeletes: 1},
		{name: "conflicting listed direct", inventory: gitfixture.RefRecord(prefix+"listed", gitfixture.HeadOID, "tree", ""), expected: all, wantErr: []error{ownedref.ErrRefConflict}},
		{name: "live symbolic listed", inventory: gitfixture.RefRecord(prefix+"listed", gitfixture.TreeOID, "tree", "refs/heads/main"), expected: all, wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "dangling first", inventory: listed, expected: all, hidden: all[1:2], wantErr: []error{ownedref.ErrRefUnreadable}, wantVerify: []int{1}},
		{name: "dangling later", inventory: listed, expected: all, hidden: all[2:], wantErr: []error{ownedref.ErrRefUnreadable}, wantVerify: []int{1, 1}},
		{name: "legacy absent", inventory: listed, expected: all, legacy: true, wantVerify: []int{1}, wantConfig: 1, wantDeletes: 1},
		{name: "legacy explicit files", expected: all[1:], legacy: true, refStorage: "files\n", wantVerify: []int{1}, wantConfig: 1},
		{
			name: "legacy packed control", inventory: listed, expected: all, legacy: true,
			files:      map[string]string{"packed-refs": gitfixture.TreeOID + " " + prefix + "listed\n"},
			wantVerify: []int{1}, wantConfig: 1, wantDeletes: 1,
		},
		{
			name: "legacy dangling later", inventory: listed, expected: all, legacy: true,
			files:      map[string]string{prefix + "missing-b": "ref: refs/heads/deleted\n"},
			wantErr:    []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef},
			wantVerify: []int{1}, wantConfig: 1,
		},
		{
			name: "legacy directory at name", expected: all[1:], legacy: true,
			files:      map[string]string{prefix + "missing-a/child": ""},
			wantErr:    []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef},
			wantVerify: []int{1}, wantConfig: 1,
		},
		{
			name: "legacy symlink parent", expected: all[1:], legacy: true,
			files:      map[string]string{"elsewhere/keep": ""},
			symlinks:   map[string]string{"refs/delegate": "../elsewhere"},
			wantErr:    []error{ownedref.ErrRefUnreadable},
			wantVerify: []int{1}, wantConfig: 1,
		},
		{
			name: "legacy file parent", expected: all[1:], legacy: true,
			files:      map[string]string{"refs/delegate/root": ""},
			wantErr:    []error{ownedref.ErrRefUnreadable},
			wantVerify: []int{1}, wantConfig: 1,
		},
		{name: "legacy reftable", expected: all[1:], legacy: true, refStorage: "reftable\n", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrLegacyUnprovable}, wantVerify: []int{1}, wantConfig: 1},
		{name: "legacy ambiguous", expected: all[1:], legacy: true, refStorage: "files\nreftable\n", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrLegacyUnprovable}, wantVerify: []int{1}, wantConfig: 1},
		{name: "legacy backend override", expected: all[1:], legacy: true, environment: "GIT_REFERENCE_BACKEND", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrLegacyUnprovable}, wantVerify: []int{1}},
		{name: "legacy storage format override", expected: all[1:], legacy: true, environment: "GIT_REF_STORAGE_FORMAT", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrLegacyUnprovable}, wantVerify: []int{1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { runDeleteRefsAbsenceCase(t, prefix, test) })
	}
}

func runDeleteRefsAbsenceCase(t *testing.T, prefix string, test deleteRefsAbsenceCase) {
	t.Helper()
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeCommonDirFixture(t, gitDir, test.files, test.symlinks)
	if test.environment != "" {
		t.Setenv(test.environment, "files")
	}
	runner := newDeleteRefsRunner(root, prefix, test.inventory, nil)
	runner.legacy = test.legacy
	runner.refStorage = test.refStorage
	runner.hidden = make(map[string]bool)
	for _, name := range test.hidden {
		runner.hidden[name] = true
	}
	expected := make([]forgetrecord.ForgetRef, 0, len(test.expected))
	for _, ref := range test.expected {
		expected = append(expected, forgetrecord.ForgetRef{Ref: ref, ExpectedOID: gitfixture.TreeOID})
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	err := (Git{Runner: runner}).DeleteRefs(context.Background(), source, prefix, expected)
	if test.wantErr == nil && err != nil {
		t.Fatalf("delete refs: %v", err)
	}
	gitfixture.AssertErrorsIs(t, err, test.wantErr)
	assertAbsenceBatchNames(t, runner.verifyInputs, test.wantVerify)
	if runner.configReads != test.wantConfig {
		t.Fatalf("ref storage config reads = %d, want %d", runner.configReads, test.wantConfig)
	}
	deletes := 0
	for _, transaction := range runner.updateInputs {
		deletes += bytes.Count(transaction, []byte("delete "))
	}
	if len(runner.updateInputs) > 1 || deletes != test.wantDeletes {
		t.Fatalf("mutating transactions = %d with %d deletes, want at most one with %d", len(runner.updateInputs), deletes, test.wantDeletes)
	}
}

// writeCommonDirFixture creates files and symlinks relative to the common
// directory; a path ending in "/child" leaves a directory at its parent.
func writeCommonDirFixture(t *testing.T, gitDir string, files, symlinks map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(gitDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range symlinks {
		path := filepath.Join(gitDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
}

// A second batch never falls back: support cannot change between batches of
// one deletion, so its unknown-command refusal is unreadable.
func TestDeleteRefsSecondBatchUnsupportedIsUnreadable(t *testing.T) {
	const prefix = "refs/delegate/root/workspaces/one/"
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := newDeleteRefsRunner(root, prefix, nil, nil)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		if len(runner.verifyInputs) == 1 && command.Args[3] == "update-ref" {
			runner.legacy = true
		}
		return baseHandler(command)
	}
	expected := []forgetrecord.ForgetRef{{Ref: prefix + "a", ExpectedOID: gitfixture.TreeOID}, {Ref: prefix + "b", ExpectedOID: gitfixture.TreeOID}}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	err := (Git{Runner: runner}).DeleteRefs(context.Background(), source, prefix, expected)
	gitfixture.AssertErrorsIs(t, err, []error{ownedref.ErrRefUnreadable, refproof.ErrUnsupported})
	if len(runner.verifyInputs) != 2 || runner.configReads != 0 || len(runner.updateInputs) != 0 {
		t.Fatalf("verify=%d config=%d mutations=%d, want 2/0/0", len(runner.verifyInputs), runner.configReads, len(runner.updateInputs))
	}
}

// assertAbsenceBatchNames checks each verify-only batch's symref-verify count.
func assertAbsenceBatchNames(t *testing.T, batches [][]byte, want []int) {
	t.Helper()
	if len(batches) != len(want) {
		t.Fatalf("absence verification batches = %d, want %d", len(batches), len(want))
	}
	for index, names := range want {
		if got := bytes.Count(batches[index], []byte("symref-verify ")); got != names {
			t.Fatalf("absence verification batch %d names = %d, want %d", index, got, names)
		}
	}
}
