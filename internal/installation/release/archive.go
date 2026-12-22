// Package release prepares a complete native installation from a distribution
// archive. The caller owns selection, activation and retirement of installations.
package release

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
)

// Archive binds a platform tarball to the checksum supplied by its package.
// SHA256 is exclusively the distribution archive digest.
type Archive struct {
	Path   string
	SHA256 string
}

// Match scripts/release_verification/contract.py and installation.py.
const (
	MaxArchiveSize = 256 << 20
	maxBinary      = 128 << 20
)

var filename = regexp.MustCompile(`^delegation-layer_([0-9]+\.[0-9]+\.[0-9]+)_(Darwin|Linux)_(amd64|arm64)\.tar\.gz$`)

// Canonical also accepts a prerelease previously observed by the native probe.
func Canonical(version string) bool {
	v := "v" + version
	return semver.Canonical(v) == v
}

// Stable checks the unprefixed, canonical release version used by the installers.
func Stable(version string) bool {
	return Canonical(version) && semver.Prerelease("v"+version) == ""
}

// NativeFilename returns the same host asset name used by the shell installer.
func NativeFilename(version string) (string, error) {
	platform := map[string]string{"darwin": "Darwin", "linux": "Linux"}[runtime.GOOS]
	if !Stable(version) || platform == "" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return "", diagnostic.Platform.Wrap(errors.New("expected a supported platform and a stable Delegate release"))
	}
	return fmt.Sprintf("delegation-layer_%s_%s_%s.tar.gz", version, platform, runtime.GOARCH), nil
}

// Version checks the archive identity without opening or trusting its contents.
func (a Archive) Version() (string, error) {
	match := filename.FindStringSubmatch(filepath.Base(a.Path))
	if !filepath.IsAbs(a.Path) || filepath.Clean(a.Path) != a.Path || match == nil ||
		!Stable(match[1]) || match[3] != runtime.GOARCH || strings.ToLower(match[2]) != runtime.GOOS {
		return "", diagnostic.ArchiveName.Wrap(errors.New("expected an absolute path to the native Delegate release archive"))
	}
	if len(a.SHA256) != sha256.Size*2 {
		return "", diagnostic.ArchiveDigest.Wrap(errors.New("expected a release archive SHA-256"))
	}
	if _, err := hex.DecodeString(a.SHA256); err != nil {
		return "", diagnostic.ArchiveDigest.Wrap(fmt.Errorf("invalid release archive SHA-256: %w", err))
	}
	return match[1], nil
}

// Homebrew reads a descriptor from the selected formula's libexec directory.
// The caller must verify formula ownership before accepting the descriptor.
func Homebrew(libexec string) (Archive, error) {
	var descriptor struct {
		Version string `json:"version"`
		Archive string `json:"archive"`
		SHA256  string `json:"sha256"`
	}
	if !filepath.IsAbs(libexec) || filepath.Clean(libexec) != libexec {
		return Archive{}, diagnostic.Descriptor.Wrap(os.ErrInvalid)
	}
	data, err := readRegular(filepath.Join(libexec, "delegate-release.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return Archive{}, diagnostic.DescriptorRead.Wrap(err)
	}
	if err = controlrecord.DecodeStrict(data, &descriptor); err != nil {
		return Archive{}, diagnostic.Descriptor.Wrap(fmt.Errorf("invalid Homebrew release descriptor: %w", err))
	}
	a := Archive{Path: filepath.Join(libexec, descriptor.Archive), SHA256: descriptor.SHA256}
	version, err := a.Version()
	if err != nil {
		return Archive{}, err
	}
	if descriptor.Archive != filepath.Base(a.Path) || version != descriptor.Version {
		return Archive{}, diagnostic.Descriptor.Wrap(errors.New("Homebrew release does not match its archive"))
	}
	return a, nil
}

func readRegular(path string, limit int64) (data []byte, resultErr error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if before.Size() > limit && limit == MaxArchiveSize {
		return nil, diagnostic.ArchiveSize.Wrap(os.ErrInvalid)
	}
	if !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > limit {
		return nil, errors.New("expected a nonempty regular release file within the size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	after, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, after) {
		return nil, diagnostic.ArchiveChanged.Wrap(errors.New("release file changed during open"))
	}
	data = make([]byte, before.Size())
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, err
	}
	if _, err := file.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		return nil, errors.Join(diagnostic.ArchiveChanged.Wrap(errors.New("release file changed during read")), err)
	}
	return data, nil
}

// Prepare reads a bounded snapshot so the data verified is exactly the data
// extracted. parent must already be a private directory owned by the installer.
// Only a successful return transfers ownership of a new directory to the caller.
func (a Archive) Prepare(ctx context.Context, parent string) (string, error) {
	return a.prepare(ctx, parent, "")
}

// RestoreOffer recreates only a missing, version-matched directory. The
// coordinator verifies the saved digest and parent before requesting it.
func (a Archive) RestoreOffer(ctx context.Context, target string) error {
	if !filepath.IsAbs(target) || target != filepath.Clean(target) {
		return os.ErrInvalid
	}
	_, err := a.prepare(ctx, filepath.Dir(target), filepath.Base(target))
	return err
}

func (a Archive) prepare(ctx context.Context, parent, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", diagnostic.Interrupted(err)
	}
	version, err := a.Version()
	if err != nil {
		return "", err
	}
	data, err := readRegular(a.Path, MaxArchiveSize)
	if err != nil {
		if pathstate.OnlyMissing(err) {
			return "", diagnostic.ArchiveMissing.Wrap(err)
		}
		return "", diagnostic.Storage(diagnostic.ArchiveRead, fmt.Errorf("read release archive: %w", err))
	}
	if !bytes.HasPrefix(data, []byte{0x1f, 0x8b, 0x08}) {
		return "", diagnostic.ArchiveGzip.Wrap(errors.New("expected a gzip distribution archive"))
	}
	digest := sha256.Sum256(data)
	if !bytes.EqualFold([]byte(hex.EncodeToString(digest[:])), []byte(a.SHA256)) {
		return "", diagnostic.ArchiveChecksum.Wrap(errors.New("release archive checksum mismatch"))
	}
	if name == "" {
		name = version + "-" + rand.Text()
	} else if !MatchesTarget(version, name) {
		return "", os.ErrInvalid
	}
	dir, err := install(ctx, parent, name, data)
	return dir, diagnostic.Storage(diagnostic.ArchiveTarget, err)
}

func MatchesTarget(version, name string) bool {
	suffix, ok := strings.CutPrefix(name, version+"-")
	return Stable(version) && ok && suffix != "" && filepath.Base(name) == name
}
