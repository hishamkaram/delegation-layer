package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocateCLIRejectsMissingAndNonExecutable(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	if _, err := LocateCLIPath(missing); err == nil {
		t.Fatal("missing executable was accepted")
	}
	nonExecutable := filepath.Join(root, "not-executable")
	if err := os.WriteFile(nonExecutable, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LocateCLIPath(nonExecutable); err == nil {
		t.Fatal("non-executable file was accepted")
	}
}

// TestLocateCLIPathResolvesWithoutReadingProviderBytes replaces the retired
// fingerprinting locator: discovery checks availability and records only the
// canonical path, so an unreadable executable is still a usable provider.
func TestLocateCLIPathResolvesWithoutReadingProviderBytes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "provider")
	if err = os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o100); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err = os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{path, alias} {
		info, locateErr := LocateCLIPath(input)
		if locateErr != nil || info != (CLIInfo{Path: path}) {
			t.Fatalf("LocateCLIPath(%q) = %+v, %v; want canonical path only", input, info, locateErr)
		}
	}
	if _, err = LocateCLIPath(root); err == nil {
		t.Fatal("directory was accepted as a provider executable")
	}
}
