package download

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
)

var errRedirect = errors.New("unexpected GitHub asset redirect")

func redirect(next *http.Request, via []*http.Request) error {
	if via[0].URL.String() == releases+"latest" {
		return http.ErrUseLastResponse
	}
	switch next.URL.Host {
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
		if len(via) <= 3 && next.URL.Scheme == "https" && next.URL.User == nil {
			return nil
		}
	}
	return errRedirect
}

func request(ctx context.Context, client *http.Client, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(req)
	if err != nil {
		// A redirected request error can contain a signed, temporary asset URL.
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		if errors.Is(err, errRedirect) {
			return nil, diagnostic.Redirect.Wrap(errRedirect)
		}
		return nil, diagnostic.Request.Wrap(errors.New("GitHub release request failed"))
	}
	if response.StatusCode >= http.StatusBadRequest || (response.StatusCode != http.StatusOK && address != releases+"latest") {
		return nil, errors.Join(diagnostic.Response.Wrap(fmt.Errorf("GitHub returned HTTP %d", response.StatusCode)), response.Body.Close())
	}
	return response, nil
}

func fetchArchive(ctx context.Context, client *http.Client, address string, file io.Writer, expected string) (resultErr error) {
	response, err := request(ctx, client, address)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, response.Body.Close()) }()
	if response.ContentLength > release.MaxArchiveSize {
		return diagnostic.ArchiveSize.Wrap(errors.New("release archive exceeds size limit"))
	}
	reader := bufio.NewReader(io.LimitReader(response.Body, release.MaxArchiveSize+1))
	header, err := reader.Peek(3)
	if err != nil {
		return err
	}
	if !bytes.Equal(header, []byte{0x1f, 0x8b, 8}) {
		return diagnostic.ArchiveGzip.Wrap(errors.New("expected a gzip distribution archive"))
	}
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), reader)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) || errors.Is(err, os.ErrPermission) {
			return diagnostic.Staging.Wrap(err)
		}
		return err
	}
	if size > release.MaxArchiveSize {
		return diagnostic.ArchiveSize.Wrap(errors.New("release archive exceeds size limit"))
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return diagnostic.ArchiveChecksum.Wrap(errors.New("release archive checksum mismatch"))
	}
	return nil
}
