package launchselectors

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scope records the caller-visible variables that choose a provider's
// configuration, credentials, sessions, and writable roots. The predecessor is
// admitted under one set; the continuing command runs under another.
type Scope struct {
	home, codexHome, configHome, dataHome, tmpDir string
}

func New(t *testing.T, root, name string) Scope {
	t.Helper()
	selectors := Scope{
		home: filepath.Join(root, name+"-home"), codexHome: filepath.Join(root, name+"-codex"),
		configHome: filepath.Join(root, name+"-config"), dataHome: filepath.Join(root, name+"-data"),
		tmpDir: filepath.Join(root, name+"-tmp"),
	}
	for _, path := range selectors.Paths() {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return selectors
}

// scopePath is every scope's PATH: the fixture CLI directory first, then the
// system directories the fake supervisor's utilities need.
func scopePath(cliDir string) string {
	return cliDir + ":/usr/bin:/bin"
}

func (s Scope) Paths() []string {
	return []string{s.home, s.codexHome, s.configHome, s.dataHome, s.tmpDir}
}

// Apply replaces the whole process environment with this scope. Each scope
// starts empty, so the recorded and caller environments hold only the values
// the test chose and no ambient credential can reach a record.
func (s Scope) Apply(t *testing.T, cliDir string) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", s.home)
	t.Setenv("CODEX_HOME", s.codexHome)
	t.Setenv("XDG_CONFIG_HOME", s.configHome)
	t.Setenv("XDG_DATA_HOME", s.dataHome)
	t.Setenv("TMPDIR", s.tmpDir)
	t.Setenv("PATH", scopePath(cliDir))
	t.Setenv("DELEGATE_PUEUE_CONFIG", filepath.Join(s.home, "scope-pueue.yml"))
}

func (s Scope) RequireRestored(t *testing.T, cliDir string) {
	t.Helper()
	for key, want := range map[string]string{
		"HOME": s.home, "CODEX_HOME": s.codexHome, "XDG_CONFIG_HOME": s.configHome,
		"XDG_DATA_HOME": s.dataHome, "TMPDIR": s.tmpDir, "PATH": scopePath(cliDir),
	} {
		if got := os.Getenv(key); got != want {
			t.Errorf("caller %s was not restored after the command", key)
		}
	}
}

// RequireOutsideTemp fails when path lies inside the simulated caller
// scope's temporary directory, which would lengthen every path allocated there.
func (s Scope) RequireOutsideTemp(t *testing.T, path string) {
	t.Helper()
	relative, err := filepath.Rel(s.tmpDir, path)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.IsLocal(relative) {
		t.Fatalf("explicit configuration %s was allocated inside the caller scope's temporary directory", path)
	}
}

func (s Scope) Home() string { return s.home }
