package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/documents"
	"github.com/hishamkaram/delegation-layer/skills"
)

const item = ".agents/skills/delegate-upgrade"

func home(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return dir
}

func enroll(t *testing.T, dir, scope string) string {
	t.Helper()
	target := filepath.Join(dir, item)
	receipts := filepath.Join(dir, ".local/share/delegation-layer/integrations")
	for _, path := range []string{filepath.Join(target, "references"), receipts} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var identity unix.Stat_t
	if err := unix.Lstat(target, &identity); err != nil {
		t.Fatal(err)
	}
	files := map[string]map[string]any{}
	for _, name := range []string{"SKILL.md", "references/workflow.md"} {
		contents := []byte("previous release " + name)
		if err := os.WriteFile(filepath.Join(target, name), contents, 0o600); err != nil {
			t.Fatal(err)
		}
		files[name] = map[string]any{"mode": 0o600, "sha256": fmt.Sprintf("%x", sha256.Sum256(contents))}
	}
	data, err := json.Marshal(map[string]any{
		"schema": 1, "target": item, "scope": scope, "source": "git+https://github.com/hishamkaram/delegation-layer.git",
		"device": fmt.Sprint(identity.Dev), "inode": fmt.Sprint(identity.Ino), "version": "0.14.0", "files": files,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(receipts, ".agents--skills--delegate-upgrade.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return target
}

func expectRefresh(t *testing.T, status string) string {
	t.Helper()
	got, err := refresh(t.Context(), func() (documents.Bundle, error) { return documents.Embedded("0.15.0") })
	if err != nil || len(got) != 1 || got[0].Status != status || (status == "pending" && got[0].Action == "") {
		t.Fatalf("expected %s, got %+v %v", status, got, err)
	}
	return got[0].Action
}

func TestRefreshOnlyChangesEnrolledSkillDataAndPreservesMode(t *testing.T) {
	dir := home(t)
	target := enroll(t, dir, "global")
	expectRefresh(t, "updated")
	for _, name := range []string{"SKILL.md", "references/workflow.md"} {
		path := filepath.Join(target, name)
		want, err := fs.ReadFile(skills.Documents(), "delegate-upgrade/"+name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(want) {
			t.Fatalf("document not refreshed: %v", err)
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("permission changed: %v %v", info, err)
		}
	}
	expectRefresh(t, "current")
}

func TestInterruptedRefreshKeepsActivationSeparate(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := RefreshSelected(ctx, filepath.Join(t.TempDir(), "delegate"), "0.15.0")
	codes := diagnostic.Codes(err)
	if !errors.Is(err, context.Canceled) || len(codes) != 1 || codes[0] != "integration_refresh_interrupted" {
		t.Fatalf("missing post-activation diagnostic: %v %v", codes, err)
	}
}

func TestRefreshUsesOnlySelectedVersionDocuments(t *testing.T) {
	dir := home(t)
	target := enroll(t, dir, "global")
	if _, err := RefreshSelected(t.Context(), filepath.Join(dir, "bin", "delegate"), "0.15.0"); err == nil {
		t.Fatal("used coordinator documents without an active installation")
	}
	name := filepath.Join(target, "SKILL.md")
	before, err := os.ReadFile(name)
	if err != nil || string(before) != "previous release SKILL.md" {
		t.Fatalf("changed skill before obtaining selected documents: %v", err)
	}
	selected := []byte("selected release fixture")
	got, err := refresh(t.Context(), func() (documents.Bundle, error) {
		bundle, loadErr := documents.Embedded("0.15.0")
		if loadErr != nil {
			return documents.Bundle{}, loadErr
		}
		bundle.Items["delegate-upgrade"]["SKILL.md"] = selected
		return bundle, nil
	})
	if err != nil || len(got) != 1 || got[0].Status != "updated" {
		t.Fatalf("refresh: %+v %v", got, err)
	}
	after, err := os.ReadFile(name)
	if err != nil || string(after) != string(selected) {
		t.Fatalf("selected version not applied: %v", err)
	}
}

func alterSkill(scenario, target string) error {
	path := filepath.Join(target, "references/workflow.md")
	switch scenario {
	case "removed":
		return os.Remove(path)
	case "modified":
		return os.WriteFile(path, []byte("user changes"), 0o600)
	case "permissions":
		return os.Chmod(path, 0o400)
	case "symlink":
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Symlink(filepath.Join(target, "SKILL.md"), path)
	case "extra":
		return os.WriteFile(filepath.Join(target, "local.md"), []byte("keep"), 0o600)
	case "extra-directory":
		return os.Mkdir(filepath.Join(target, "custom"), 0o700)
	case "attributes":
		return unix.Setxattr(path, "user.delegatetest", []byte("retain"), 0)
	}
	return nil
}

func TestChangedOrRevokedIntegrationStaysPending(t *testing.T) {
	for _, scenario := range []string{"project", "removed", "modified", "permissions", "symlink", "extra", "extra-directory", "attributes"} {
		t.Run(scenario, func(t *testing.T) {
			dir := home(t)
			scope := "global"
			if scenario == "project" {
				scope = "project"
			}
			target := enroll(t, dir, scope)
			path := filepath.Join(target, "references/workflow.md")
			if err := alterSkill(scenario, target); err != nil {
				t.Fatal(err)
			}
			action := expectRefresh(t, "pending")
			checkAction(t, scenario, action)
			got, readErr := os.ReadFile(filepath.Join(target, "SKILL.md"))
			if readErr != nil || string(got) != "previous release SKILL.md" {
				t.Fatal("changed a partially eligible skill")
			}
			if scenario == "removed" {
				if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
					t.Fatal("removed skill file came back")
				}
			}
		})
	}
}

func TestNativePluginCacheIsNeverAuthorityToInstallOrGrantTrust(t *testing.T) {
	dir := home(t)
	cache := filepath.Join(dir, ".codex/plugins/cache/delegation-layer/delegation-layer")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	expectRefresh(t, "pending")
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 0 {
		t.Fatalf("plugin cache changed: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dir, ".codex/config.toml")); !os.IsNotExist(err) {
		t.Fatal("provider configuration created")
	}
}

func checkAction(t *testing.T, scenario, action string) {
	t.Helper()
	if word := map[string]string{"project": "receipt", "modified": "content", "permissions": "permissions", "extra": "layout"}[scenario]; word != "" && !strings.Contains(action, word) {
		t.Errorf("%s not explained by %s", scenario, action)
	}
}
