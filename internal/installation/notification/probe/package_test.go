package probe_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification/probe"
)

func selectedBin(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(filepath.Join(root, "0.9.1-random"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("0.9.1-random", bin); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestNpmDetectsOnlyANewerStablePackage(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "scripts/installer/cli/launch.mjs")
	i := activation.Installation{Channel: "npm", Source: source, Bin: selectedBin(t), Node: filepath.Join(root, "bin", "node")}
	for _, version := range []string{"0.9.0", "0.9.1", "0.10.0", "0.11.0-beta"} {
		payload := fmt.Sprintf(`{"name":"delegation-layer","version":%q,"bin":{"delegate":"scripts/installer/cli/launch.mjs"}}`, version)
		if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := probe.Check(t.Context(), i)
		if (version == "0.11.0-beta") != (err != nil) {
			t.Fatalf("version %s, error %v", version, err)
		}
		if err != nil && !strings.Contains(err.Error(), "npm_metadata_invalid") {
			t.Fatalf("local package failure misdiagnosed: %v", err)
		}
		var want []string
		if version == "0.10.0" {
			want = []string{i.Node, source, "--activate-package"}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("version %s returned %q", version, got)
		}
	}
}

func TestHomebrewChecksSelectedKegAndBindsItsArchive(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keg := filepath.Join(root, "Cellar", "delegation-layer", "0.10.0")
	libexec := filepath.Join(keg, "libexec")
	opt := filepath.Join(root, "opt", "delegation-layer")
	for _, dir := range []string{libexec, filepath.Dir(opt)} {
		if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
			t.Fatal(mkErr)
		}
	}
	if err = os.Symlink(keg, opt); err != nil {
		t.Fatal(err)
	}
	source, err := probe.HomebrewSource(libexec)
	if err != nil || source != filepath.Join(opt, "bin", "delegate") {
		t.Fatalf("source %q %v", source, err)
	}
	arch := map[string]string{"darwin": "Darwin", "linux": "Linux"}[runtime.GOOS] + "_" + runtime.GOARCH
	archive := "delegation-layer_0.10.0_" + arch + ".tar.gz"
	digest := strings.Repeat("f", 64)
	data := fmt.Sprintf(`{"version":"0.10.0","archive":%q,"sha256":%q}`, archive, digest)
	if err = os.WriteFile(filepath.Join(libexec, "delegate-release.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	i := activation.Installation{Channel: "homebrew", Source: source, Bin: selectedBin(t)}
	got, err := probe.Check(t.Context(), i)
	want := []string{source, "upgrade", "--archive", filepath.Join(opt, "libexec", archive), "--archive-sha256", digest, "--install-dir", i.Bin, "--source", source, "--channel", "homebrew"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q %v", got, err)
	}
	old := filepath.Join(filepath.Dir(keg), "0.9.0", "libexec")
	if err = os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = probe.HomebrewSource(old); err == nil {
		t.Fatal("accepted a stale keg")
	}
}
