package ccrhome

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchdir"
)

func Install(t *testing.T) (workspace, ccrHome string) {
	t.Helper()
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	workspace = scratchdir.New(t, userHome, "delegation-ccr-workspace-")
	ccrHome = scratchdir.New(t, userHome, "delegation-ccr-home-")
	ccrPath := filepath.Join(ccrHome, "ccr")
	if err := os.WriteFile(ccrPath, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", ccrHome)
	t.Setenv("PATH", ccrHome)
	return workspace, ccrHome
}
