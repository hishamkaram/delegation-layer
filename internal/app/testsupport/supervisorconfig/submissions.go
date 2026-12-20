package supervisorconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

// RequirePrivate compares the private pair's stashed adds with want.
func RequirePrivate(t *testing.T, logPath, want string) {
	t.Helper()
	if got := ReadSubmissions(t, logPath); got != want {
		t.Fatalf("private supervisor submissions = %q, want %q", got, want)
	}
}

// ReadSubmissions returns a fake supervisor's submission log; an absent log
// means no submission.
func ReadSubmissions(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

// WriteExternal writes a ready external configuration that the
// fixture's fake client serves from the configuration's directory, so an
// explicit --pueue-config names a live supervisor other than the private one.
func WriteExternal(t *testing.T) string {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	configPath := filepath.Join(base, "pueue.json")
	config, err := json.Marshal(map[string]map[string]string{"shared": {
		"pueue_directory":    filepath.Join(base, "data"),
		"runtime_directory":  filepath.Join(base, "runtime"),
		"unix_socket_path":   filepath.Join(base, "runtime", "pueue.sock"),
		"alias_file":         filepath.Join(base, "aliases"),
		"pid_path":           filepath.Join(base, "runtime", "pueue.pid"),
		"shared_secret_path": filepath.Join(base, "secret"),
		"daemon_cert":        filepath.Join(base, "cert"),
		"daemon_key":         filepath.Join(base, "key"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, configPath, config)
	testfile.Write(t, filepath.Join(base, "ready"), nil)
	return configPath
}
