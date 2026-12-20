package modeldiscovery_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestModelsArguments(t *testing.T) {
	for _, args := range [][]string{
		{"models", "--provider", "codex:exec", "--json"},
		{"models", "--provider", "antigravity:print", "--cwd", "/workspace"},
	} {
		parsed, err := app.ParseArguments(args)
		if err != nil || parsed.Command != "models" {
			t.Fatalf("parse %v: %+v %v", args, parsed, err)
		}
	}
	for _, args := range [][]string{
		{"models"},
		{"models", "--provider", "codex:exec", "--cwd", "relative"},
		{"models", "--provider", "codex:exec", "--effort", "high"},
	} {
		if _, err := app.ParseArguments(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestModelsUnavailableProviderHasJSON(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	cwd := supervisorfixturepaths.CanonicalTempDir(t)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"--root", root, "models", "--provider", "missing:provider", "--cwd", cwd, "--json"}, &stdout, &stderr, app.Dependencies{})
	var response modeldiscovery.Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("non-JSON response: %s (%v)", stdout.String(), err)
	}
	if code != 2 || response.Status != "unavailable" || response.Complete || len(response.Models) != 0 || stderr.Len() != 0 {
		t.Fatalf("incorrect result: %d %+v stderr=%s", code, response, stderr.String())
	}
}

func TestModelsInvalidDirectoriesUseInvalidRequestExitCode(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	workspaceFile := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "workspace-file")
	if err := os.WriteFile(workspaceFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{workspaceFile, root} {
		t.Run(filepath.Base(cwd), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := app.Run([]string{"--root", root, "models", "--provider", "missing:provider", "--cwd", cwd, "--json"}, &stdout, &stderr, app.Dependencies{})
			var response modeldiscovery.Response
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("non-JSON response: %s (%v)", stdout.String(), err)
			}
			if code != 2 || response.Status != "failed" || stderr.Len() != 0 {
				t.Fatalf("invalid request result: code=%d response=%+v stderr=%s", code, response, stderr.String())
			}
		})
	}
}
