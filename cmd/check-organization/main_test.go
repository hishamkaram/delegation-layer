package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCandidatePlacement(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	command := exec.Command("git", "init", "--quiet", root)
	command.Dir = root
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(root, "x")
	if err := os.Mkdir(owner, 0o700); err != nil {
		t.Fatal(err)
	}
	// Untracked files must participate before the first commit, too.
	for _, name := range []string{"x_read.go", "x_access.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := check(root)
	if err == nil || !strings.Contains(err.Error(), "x_access.go") || !strings.Contains(err.Error(), "x_read.go") {
		t.Fatalf("missing family diagnostic for untracked files: %v", err)
	}
	for _, name := range []string{"read.go", "access.go"} {
		if err := os.Rename(filepath.Join(root, "x_"+name), filepath.Join(owner, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := check(root); err != nil {
		t.Fatal(err)
	}
}

// A combined, otherwise unremarkably named migration test previously
// escaped the filename check. A fresh repository has no comparison base.
func TestCombinedMigrationRequiresOwnershipDecision(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if err := exec.Command("git", "init", "--quiet", root).Run(); err != nil {
		t.Fatal(err)
	}
	source := "package app\n\nimport \"testing\"\n\nfunc TestCallbackRecovery(t *testing.T) {\n" +
		strings.Repeat("  t.Log(\"callback\")\n", 1235) + "}\nfunc TestRetargetSocket(t *testing.T) {\n" +
		strings.Repeat("  t.Log(\"target\")\n", 1238) + "}\n"
	if err := os.WriteFile(filepath.Join(root, "migration_test.go"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	err := check(root)
	if err == nil || !strings.Contains(err.Error(), "migration_test.go") || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("combined test without ownership decision accepted or wrong failure: %v", err)
	}
}

func writeModule(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/owner\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUnselectedSourceCannotImportOuterOwner(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if err := exec.Command("git", "init", "--quiet", root).Run(); err != nil {
		t.Fatal(err)
	}
	writeModule(t, root)
	dir := filepath.Join(root, "internal", "task", "claim")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "claim_linux.go")
	write := func(target string) {
		t.Helper()
		source := "//go:build offlinefixture\n\npackage claim\nimport _ " + target + "\n"
		if err := os.WriteFile(file, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("\x60example.org/owner/internal/taskdir\x60")
	if err := check(root); err == nil || !strings.Contains(err.Error(), "domain imports runtime") || !strings.Contains(err.Error(), "claim_linux.go") {
		t.Fatalf("missed tagged dependency: %v", err)
	}
	write("\"example.org/owner/internal/task/recordid\"")
	if err := check(root); err != nil {
		t.Fatal(err)
	}
}
