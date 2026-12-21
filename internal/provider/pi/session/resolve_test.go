package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
)

func TestResolveNativeSessionDirectoryUsesEffectiveSettings(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	agentDir := filepath.Join(home, "agent")
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(home, "global-sessions")
	project := filepath.Join(home, "project-sessions")
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"sessionDir":"`+global+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), []byte(`{"sessionDir":"`+project+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Resolve(pienv.Profile{Home: home, AgentDir: agentDir}, workspace)
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.CanonicalizePath(project)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("session directory=%q want=%q", got, want)
	}
}

func TestResolveNativeSessionDirectoryResolvesRelativeSettingFromWorkspace(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	agentDir := filepath.Join(home, "agent")
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), []byte(`{"sessionDir":".pi/sessions"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Resolve(pienv.Profile{Home: home, AgentDir: agentDir}, workspace)
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.CanonicalizePath(filepath.Join(workspace, ".pi", "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("relative session directory=%q want=%q", got, want)
	}
}

func TestResolveNativeSessionDirectoryRejectsExistingFile(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	agentDir := filepath.Join(home, "agent")
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(home, "session-file")
	if err := os.WriteFile(selected, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := []byte(`{"sessionDir":"` + selected + `"}`)
	if err := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Resolve(pienv.Profile{Home: home, AgentDir: agentDir}, workspace); !errors.Is(err, picontract.ErrUnsupportedProfile) {
		t.Fatalf("error=%v want unsupported profile", err)
	}
}

func TestResolveNativeSessionDirectoryNormalizesFileURL(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	agentDir := filepath.Join(home, "agent")
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(home, "file-url-sessions")
	uri := "file://" + filepath.ToSlash(selected)
	settings := []byte(`{"sessionDir":"` + uri + `"}`)
	if err := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Resolve(pienv.Profile{Home: home, AgentDir: agentDir}, workspace)
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.CanonicalizePath(selected)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("session directory=%q want=%q", got, want)
	}
}

func TestDefaultSessionDirectoryStripsOnlyOneLeadingSeparator(t *testing.T) {
	agentDir := pifixture.CanonicalTempDir(t)
	got, err := defaultSessionDirectory(agentDir, `/\project`)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(agentDir, "sessions", "---project--")
	if got != want {
		t.Fatalf("session directory=%q want=%q", got, want)
	}
}

func TestResolveNativeSessionDirectoryUsesNativeDefaultForEmptySetting(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	agentDir := filepath.Join(home, "agent")
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".pi", "settings.json"), []byte(`{"sessionDir":""}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Resolve(pienv.Profile{Home: home, AgentDir: agentDir}, workspace)
	if err != nil {
		t.Fatal(err)
	}
	want, err := defaultSessionDirectory(agentDir, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("session directory=%q want native default %q", got, want)
	}
}

func TestResolveNativeSessionDirectoryPinsEnvironmentSelector(t *testing.T) {
	home := pifixture.CanonicalTempDir(t)
	selected := filepath.Join(home, "selected")
	got, err := Resolve(pienv.Profile{
		Home: home, AgentDir: filepath.Join(home, "agent"), SessionDir: selected, SessionDirExplicit: true,
	}, filepath.Join(home, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.CanonicalizePath(selected)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("session directory=%q want=%q", got, want)
	}
}
