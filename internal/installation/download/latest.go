// Package download fetches a shell installation's newer stable distribution.
// It never selects a release, alters the installed files or starts an upgrade.
package download

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/download/internal/staging"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
)

const releases = "https://github.com/hishamkaram/delegation-layer/releases/"

// Latest returns a zero archive when no newer stable release is available.
// Always call the returned function. On success it removes the staging
// files after use. On failure it reports the result of immediate cleanup.
// The activation owner must still verify the exact bytes it extracts.
func Latest(ctx context.Context, current string) (release.Archive, func() error, error) {
	archive, cleanup, err := latest(ctx, current, http.DefaultTransport)
	return archive, cleanup, diagnostic.Interrupted(err)
}

// The archive is about 45 MB, so a slow connection needs minutes.
const (
	metadataLimit = 2 * time.Minute
	archiveLimit  = 10 * time.Minute
)

func noop() error { return nil }

func latest(ctx context.Context, current string, transport http.RoundTripper) (release.Archive, func() error, error) {
	if err := ctx.Err(); err != nil {
		return release.Archive{}, noop, err
	}
	if !release.Stable(current) {
		return release.Archive{}, noop, diagnostic.CurrentVersion.Wrap(errors.New("cannot compare an unrecognized current Delegate version"))
	}
	client := &http.Client{Transport: transport, Timeout: metadataLimit, CheckRedirect: redirect}
	next, err := latestVersion(ctx, client)
	if err != nil {
		return release.Archive{}, noop, diagnostic.Metadata.Wrap(diagnostic.Interrupted(fmt.Errorf("check latest Delegate release: %w", err)))
	}
	if semver.Compare("v"+next, "v"+current) <= 0 {
		return release.Archive{}, noop, nil
	}
	name, err := release.NativeFilename(next)
	if err != nil {
		return release.Archive{}, noop, err
	}
	base := releases + "download/v" + next + "/"
	digest, err := checksum(ctx, client, base, name)
	if err != nil {
		return release.Archive{}, noop, diagnostic.ManifestRead.Wrap(diagnostic.Interrupted(fmt.Errorf("check Delegate release manifest: %w", err)))
	}
	file, cleanup, err := staging.Create(name)
	if err != nil {
		return failedDownload(diagnostic.Staging.Wrap(err), cleanup())
	}
	archive := release.Archive{Path: file.Name(), SHA256: digest}
	download := *client
	download.Timeout = archiveLimit
	transfer := fetchArchive(ctx, &download, base+name, file, digest)
	if err = errors.Join(diagnostic.Transfer.Wrap(diagnostic.Interrupted(transfer)), diagnostic.Staging.Wrap(file.Close()), diagnostic.Interrupted(ctx.Err())); err != nil {
		return failedDownload(fmt.Errorf("download Delegate release archive: %w", err), cleanup())
	}
	return archive, cleanup, nil
}

func failedDownload(primary, cleanup error) (release.Archive, func() error, error) {
	return release.Archive{}, func() error { return cleanup }, primary
}

func latestVersion(ctx context.Context, client *http.Client) (version string, resultErr error) {
	response, err := request(ctx, client, releases+"latest")
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, response.Body.Close()) }()
	target, err := response.Location()
	if err != nil || response.StatusCode < 300 || response.StatusCode >= 400 {
		return "", fmt.Errorf("expected GitHub's latest release tag redirect (HTTP %d)", response.StatusCode)
	}
	version, ok := strings.CutPrefix(target.String(), releases+"tag/v")
	if !ok || !release.Stable(version) {
		return "", errors.New("unexpected latest Delegate release tag")
	}
	return version, nil
}

// Match scripts/release_verification/archive/checksum.py, including its
// 64 KiB limit, exact separator, and rejection of duplicate names.
var checksumLine = regexp.MustCompile(`^([0-9a-fA-F]{64})  ([ -~]+)$`)

func checksum(ctx context.Context, client *http.Client, base, name string) (digest string, resultErr error) {
	response, err := request(ctx, client, base+"checksums.txt")
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, response.Body.Close()) }()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", diagnostic.Manifest.Wrap(errors.New("invalid Delegate checksum file size"))
	}
	seen := map[string]bool{}
	for line := range bytes.Lines(data) {
		match := checksumLine.FindSubmatch(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")))
		if match == nil || bytes.ContainsAny(match[2], "/\\") || seen[string(match[2])] {
			return "", diagnostic.Manifest.Wrap(errors.New("invalid or duplicate Delegate checksum entry"))
		}
		seen[string(match[2])] = true
		if string(match[2]) == name {
			digest = strings.ToLower(string(match[1]))
		}
	}
	if digest == "" {
		return "", diagnostic.ManifestMissing.Wrap(errors.New("missing checksum for native Delegate release"))
	}
	return digest, nil
}
