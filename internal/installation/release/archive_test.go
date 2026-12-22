package release_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/release"
)

func distribution(t *testing.T, names ...string) release.Archive {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	bundle := tar.NewWriter(gz)
	for _, name := range names {
		header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(name))}
		if name == "link" {
			header = &tar.Header{Name: "pueued", Typeflag: tar.TypeSymlink, Linkname: "delegate"}
		}
		if err := bundle.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size != 0 {
			if _, err := io.WriteString(bundle, name); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(bundle.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	platform := map[string]string{"darwin": "Darwin", "linux": "Linux"}[runtime.GOOS]
	name := fmt.Sprintf("delegation-layer_0.15.0_%s_%s.tar.gz", platform, runtime.GOARCH)
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return release.Archive{Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))}
}

func privateDirectory(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrepareHomebrewDistribution(t *testing.T) {
	roles := []string{"delegate", "delegate-run", "pueue", "pueued"}
	archive := distribution(t, roles...)
	libexec := filepath.Dir(archive.Path)
	write := func(version, name string) {
		descriptor := fmt.Sprintf(`{"version":%q,"archive":%q,"sha256":%q}`, version, name, archive.SHA256)
		if err := os.WriteFile(filepath.Join(libexec, "delegate-release.json"), []byte(descriptor), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	name := filepath.Base(archive.Path)
	write("0.15.0", "../"+name)
	if _, err := release.Homebrew(libexec); err == nil {
		t.Fatal("accepted external archive")
	}
	write("0.14.0", name)
	if _, err := release.Homebrew(libexec); err == nil {
		t.Fatal("accepted a different version")
	}
	write("0.15.0", name)
	loaded, err := release.Homebrew(libexec)
	if err != nil || loaded != archive {
		t.Fatalf("read distribution: %+v %v", loaded, err)
	}
	parent := privateDirectory(t)
	first, err := loaded.Prepare(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loaded.Prepare(t.Context(), parent)
	if err != nil || first == second {
		t.Fatalf("replaced an earlier installation: %s %v", second, err)
	}
	for _, dir := range []string{first, second} {
		verifyInstallation(t, parent, dir, roles)
	}
}

func verifyInstallation(t *testing.T, parent, dir string, roles []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || filepath.Dir(dir) != parent || len(entries) != len(roles) {
		t.Fatalf("invalid release directory %s: %v %v", dir, entries, err)
	}
	for _, role := range roles {
		info, err := os.Lstat(filepath.Join(dir, role))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o700 || info.Size() != int64(len(role)) {
			t.Fatalf("invalid %s executable: %v %v", role, info, err)
		}
	}
}

func TestRejectInvalidReleaseWithoutPublication(t *testing.T) {
	complete := distribution(t, "delegate", "delegate-run", "pueue", "pueued")
	for scenario, archive := range map[string]release.Archive{
		"missing":   distribution(t, "delegate", "delegate-run", "pueue"),
		"duplicate": distribution(t, "delegate", "delegate-run", "pueue", "pueued", "delegate"),
		"link":      distribution(t, "delegate", "delegate-run", "pueue", "link"),
		"traversal": distribution(t, "delegate", "delegate-run", "pueue", "../pueued"),
		"digest":    {Path: complete.Path, SHA256: strings.Repeat("0", 64)},
		"platform":  {Path: filepath.Join(filepath.Dir(complete.Path), "delegation-layer_0.15.0_Windows_amd64.tar.gz"), SHA256: complete.SHA256},
	} {
		t.Run(scenario, func(t *testing.T) {
			parent := privateDirectory(t)
			if dir, err := archive.Prepare(t.Context(), parent); err == nil || dir != "" {
				t.Fatalf("invalid distribution prepared: %s %v", dir, err)
			}
			if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
				t.Fatalf("unexpected retained files: %v %v", entries, err)
			}
		})
	}
	parent := privateDirectory(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := complete.Prepare(ctx, parent); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "upgrade_canceled") {
		t.Fatalf("canceled preparation: %v", err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := complete.Prepare(t.Context(), alias); err == nil {
		t.Fatal("accepted redirected release directory")
	}
}

func TestRestoreMissingOfferRequiresMatchingReleaseAndNeverReplaces(t *testing.T) {
	a := distribution(t, "delegate", "delegate-run", "pueue", "pueued")
	parent := privateDirectory(t)
	target := filepath.Join(parent, "0.15.0-pending")
	if err := a.RestoreOffer(t.Context(), filepath.Join(parent, "0.14.0-other")); err == nil {
		t.Fatal("wrong version accepted")
	}
	wrong := a
	wrong.SHA256 = strings.Repeat("1", 64)
	if err := wrong.RestoreOffer(t.Context(), target); err == nil {
		t.Fatal("wrong digest accepted")
	}
	if err := a.RestoreOffer(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.RestoreOffer(t.Context(), target); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second publication: %v", err)
	}
	after, err := os.Stat(target)
	if err != nil || !os.SameFile(info, after) {
		t.Fatalf("offer replaced: %v", err)
	}
}
