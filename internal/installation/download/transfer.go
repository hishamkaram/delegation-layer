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

	"github.com/hishamkaram/delegation-layer/internal/installation/release"
)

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
	return errors.New("unexpected GitHub asset redirect")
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
		return nil, errors.New("GitHub release request failed, check network access and retry")
	}
	if response.StatusCode != http.StatusOK && address != releases+"latest" {
		return nil, errors.Join(fmt.Errorf("GitHub returned HTTP %d", response.StatusCode), response.Body.Close())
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
		return errors.New("release archive exceeds size limit")
	}
	reader := bufio.NewReader(io.LimitReader(response.Body, release.MaxArchiveSize+1))
	header, err := reader.Peek(3)
	if err != nil || !bytes.Equal(header, []byte{0x1f, 0x8b, 8}) {
		return errors.New("expected a gzip distribution archive")
	}
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), reader)
	if err != nil {
		return err
	}
	if size > release.MaxArchiveSize {
		return errors.New("release archive exceeds size limit")
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return errors.New("release archive checksum mismatch")
	}
	return nil
}
