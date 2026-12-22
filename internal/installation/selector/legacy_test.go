package selector_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestLegacyRequiresCompleteRecordedInstallation(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, channel := range []string{"npm", "homebrew"} {
		t.Run(channel, func(t *testing.T) {
			i := activation.Installation{Channel: channel, Source: filepath.Join(home, "opt", "delegation-layer", "bin", "delegate")}
			bin, sup := legacyDirs(t, home, channel)
			client := filepath.Join(sup, "pueue")
			daemon := filepath.Join(sup, "pueued")
			layout, err := selector.Legacy(i, client, daemon)
			if err != nil || layout.Previous != bin || layout.SupervisorDir() != sup || !layout.External {
				t.Fatalf("invalid layout %+v: %v", layout, err)
			}
			if _, err = selector.Legacy(i, client, filepath.Join(home, "pueued")); err == nil {
				t.Fatal("mismatched daemon accepted")
			}
			if err = os.Remove(filepath.Join(bin, "delegate-run")); err != nil {
				t.Fatal(err)
			}
			if _, err = selector.Legacy(i, client, daemon); err == nil {
				t.Fatal("incomplete legacy release accepted")
			}
		})
	}
}

func legacyDirs(t *testing.T, home, channel string) (string, string) {
	t.Helper()
	bin := filepath.Join(home, ".local", "bin")
	sup := bin
	if channel == "homebrew" {
		keg := filepath.Join(home, "Cellar", "delegation-layer", "0.14.0")
		bin = filepath.Join(keg, "bin")
		sup = filepath.Join(keg, "libexec")
	}
	for _, dir := range []string{bin, sup} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		dir := bin
		if role == "pueue" || role == "pueued" {
			dir = sup
		}
		if err := os.WriteFile(filepath.Join(dir, role), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return bin, sup
}
