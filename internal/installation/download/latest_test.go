package download

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
)

type testTransport func(*http.Request) (*http.Response, error)

func (fn testTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func response(code int, location string, data []byte) *http.Response {
	headers := http.Header{}
	if location != "" {
		headers.Set("Location", location)
	}
	return &http.Response{StatusCode: code, Header: headers, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}
}

func archiveFixture(t *testing.T) (string, []byte) {
	t.Helper()
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		if err := archive.WriteHeader(&tar.Header{Name: role, Mode: 0o755, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	osName := map[string]string{"linux": "Linux", "darwin": "Darwin"}[runtime.GOOS]
	return fmt.Sprintf("delegation-layer_0.14.10_%s_%s.tar.gz", osName, runtime.GOARCH), data.Bytes()
}

const (
	root     = "https://github.com/hishamkaram/delegation-layer/releases/"
	baseURL  = root + "download/v0.14.10/"
	assetURL = "https://release-assets.githubusercontent.com/example?signature=private"
)

func TestLatestVerifiesNativeReleaseAndTransfersCleanup(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	name, data := archiveFixture(t)
	want := fmt.Sprintf("%x", sha256.Sum256(data))
	transport := testTransport(func(req *http.Request) (*http.Response, error) {
		// An archive needs minutes on a slow connection; the small files do not.
		checkTimeAllowed(t, req, req.URL.String() == baseURL+name || req.URL.String() == assetURL)
		if req.Method != "GET" || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected request")
		}
		switch req.URL.String() {
		case root + "latest":
			return response(302, root+"tag/v0.14.10", nil), nil
		case baseURL + "checksums.txt":
			return response(200, "", []byte(want+"  "+name+"\n")), nil
		case baseURL + name:
			return response(302, assetURL, nil), nil
		case assetURL:
			return response(200, "", data), nil
		default:
			return nil, errors.New("unexpected release URL")
		}
	})
	got, cleanup, err := latest(t.Context(), "0.14.9", transport)
	t.Cleanup(func() {
		if cleanupErr := cleanup(); cleanupErr != nil {
			t.Error(cleanupErr)
		}
		checkEmpty(t, temp)
	})
	if err != nil || got.SHA256 != want || filepath.Base(got.Path) != name {
		t.Fatalf("download: %+v %v", got, err)
	}
	parent := t.TempDir()
	if err = os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = got.Prepare(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
}

// checkTimeAllowed wants minutes for an archive, which a slow connection needs,
// and less for the small files.
func checkTimeAllowed(t *testing.T, req *http.Request, archive bool) {
	t.Helper()
	if end, limited := req.Context().Deadline(); !limited || (time.Until(end) > 5*time.Minute) != archive {
		t.Errorf("%s: %v left", req.URL.Path, time.Until(end))
	}
}

func checkEmpty(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatalf("download files remained: %v %v", entries, err)
	}
}

func TestLatestDoesNotDownloadAnOlderOrUnrecognizedRelease(t *testing.T) {
	for _, tc := range []struct {
		target string
		reject bool
	}{
		{root + "tag/v0.14.9", false},
		{root + "tag/v0.14.8", false},
		{root + "tag/v0.14.10-rc.1", true},
		{"https://other.example/releases/tag/v0.14.10", true},
	} {
		transport := testTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != root+"latest" {
				t.Fatal("downloaded unselected package")
			}
			return response(302, tc.target, nil), nil
		})
		got, cleanup, err := latest(t.Context(), "0.14.9", transport)
		if (err != nil) != tc.reject || got.Path != "" || cleanup() != nil {
			t.Fatalf("tag %s: %+v %v", tc.target, got, err)
		}
	}
}

func TestLatestRefusesUnverifiedAssetsWithoutLeavingFiles(t *testing.T) {
	name, data := archiveFixture(t)
	line := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	for _, scenario := range []string{"duplicate", "oversize-manifest", "wrong-digest", "oversize-archive", "foreign-redirect", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			transport := testTransport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.String() {
				case root + "latest":
					return response(302, root+"tag/v0.14.10", nil), nil
				case baseURL + "checksums.txt":
					switch scenario {
					case "duplicate":
						return response(200, "", []byte(line+line)), nil
					case "oversize-manifest":
						return response(200, "", []byte(strings.Repeat("x", 65537))), nil
					}
					return response(200, "", []byte(line)), nil
				case baseURL + name:
					return failedAsset(t, scenario, data), nil
				case assetURL:
					return nil, errors.New("read " + assetURL)
				}
				t.Fatal("unexpected download")
				return nil, os.ErrInvalid
			})
			got, cleanup, err := latest(t.Context(), "0.14.9", transport)
			if err == nil || got.Path != "" || cleanup() != nil || strings.Contains(err.Error(), "signature=") {
				t.Fatalf("expected a redacted download failure, got %+v %v", got, err)
			}
			want := map[string]string{"duplicate": "release_manifest_invalid", "oversize-manifest": "release_manifest_invalid", "wrong-digest": "release_archive_checksum_mismatch", "oversize-archive": "release_archive_too_large", "foreign-redirect": "release_redirect_rejected", "unavailable": "release_request_failed"}
			if codes := diagnostic.Codes(err); len(codes) != 1 || string(codes[0]) != want[scenario] {
				t.Errorf("wrong download diagnosis %v", codes)
			}
			checkEmpty(t, temp)
		})
	}
}

func failedAsset(t *testing.T, scenario string, data []byte) *http.Response {
	t.Helper()
	switch scenario {
	case "wrong-digest":
		return response(200, "", data[:len(data)-1])
	case "oversize-archive":
		asset := response(200, "", data)
		asset.ContentLength = (256 << 20) + 1
		return asset
	case "foreign-redirect":
		return response(302, "https://other.example/?signature=private", nil)
	case "unavailable":
		return response(302, assetURL, nil)
	default:
		t.Fatal("downloaded despite invalid checksums")
	}
	return nil
}

func TestInvalidCurrentOrCancellationNeverSelectsAnArchive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, cleanup, err := Latest(ctx, "0.14.9")
	if !errors.Is(err, context.Canceled) || got.Path != "" || cleanup() != nil {
		t.Fatalf("cancellation lost: %v", err)
	}
	got, cleanup, err = latest(t.Context(), "dev", testTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("checked for updates without knowing the installed version")
		return nil, os.ErrInvalid
	}))
	if err == nil || got.Path != "" || cleanup() != nil {
		t.Fatal("unknown version initiated an upgrade")
	}
}

func TestFailedTransferReportsDirectoryCleanup(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	name, data := archiveFixture(t)
	line := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	transport := testTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case root + "latest":
			return response(302, root+"tag/v0.14.10", nil), nil
		case baseURL + "checksums.txt":
			return response(200, "", []byte(line)), nil
		case baseURL + name:
			dirs, err := os.ReadDir(temp)
			if err != nil || len(dirs) != 1 {
				t.Fatalf("missing download staging: %v", err)
			}
			// The transfer fails verification and the nonempty directory cannot be removed.
			if err := os.WriteFile(filepath.Join(temp, dirs[0].Name(), "occupied"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return failedAsset(t, "wrong-digest", data), nil
		default:
			return nil, os.ErrInvalid
		}
	})
	got, cleanup, err := latest(t.Context(), "0.14.9", transport)
	cleanupErr := cleanup()
	if err == nil || got.Path != "" || cleanupErr == nil {
		t.Fatalf("lost transfer or removal failure: %+v %v %v", got, err, cleanupErr)
	}
}

func TestDownloadCleanupRefusesReplacement(t *testing.T) {
	for _, item := range []string{"parent", "directory", "archive", "failed-transfer"} {
		t.Run(item, func(t *testing.T) {
			checkReplacedDownload(t, item)
		})
	}
}

func checkReplacedDownload(t *testing.T, item string) {
	t.Helper()
	temp := filepath.Join(t.TempDir(), "parent")
	if err := os.Mkdir(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temp)
	name, data := archiveFixture(t)
	line := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	var replacement string
	transport := testTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case root + "latest":
			return response(302, root+"tag/v0.14.10", nil), nil
		case baseURL + "checksums.txt":
			return response(200, "", []byte(line)), nil
		case baseURL + name:
			if item == "failed-transfer" {
				dirs, err := os.ReadDir(temp)
				if err != nil || len(dirs) != 1 {
					t.Fatal("missing staged download")
				}
				replacement = filepath.Join(temp, dirs[0].Name(), name)
				replaceDownload(t, replacement, "directory")
				return failedAsset(t, "wrong-digest", data), nil
			}
			return response(200, "", data), nil
		default:
			return nil, os.ErrInvalid
		}
	})
	archive, cleanup, err := latest(t.Context(), "0.14.9", transport)
	if item != "failed-transfer" && err == nil {
		replacement = archive.Path
		replaceDownload(t, replacement, item)
	}
	cleanupErr := cleanup()
	got, readErr := os.ReadFile(replacement)
	if (err != nil) != (item == "failed-transfer") || cleanupErr == nil || readErr != nil || string(got) != "keep" {
		t.Fatalf("download %v cleanup %v replacement %q %v", err, cleanupErr, got, readErr)
	}
}

func replaceDownload(t *testing.T, path, item string) {
	t.Helper()
	moved := path
	switch item {
	case "directory":
		moved = filepath.Dir(path)
	case "parent":
		moved = filepath.Dir(filepath.Dir(path))
	}
	if err := os.Rename(moved, moved+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTransportErrorsKeepTheirCauseBeforeArchiveInspection(t *testing.T) {
	name, data := archiveFixture(t)
	line := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	for _, tc := range []struct {
		reason diagnostic.Code
		fault  error
	}{
		{"release_http_error", nil},
		{"upgrade_deadline_exceeded", context.DeadlineExceeded},
		{"release_transfer_incomplete", io.ErrUnexpectedEOF},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			transport := testTransport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.String() {
				case root + "latest":
					if tc.fault == nil {
						return response(403, "", nil), nil
					}
					return response(302, root+"tag/v0.14.10", nil), nil
				case baseURL + "checksums.txt":
					return response(200, "", []byte(line)), nil
				case baseURL + name:
					asset := response(200, "", data)
					asset.Body = io.NopCloser(iotest.ErrReader(tc.fault))
					return asset, nil
				default:
					return nil, os.ErrInvalid
				}
			})
			got, cleanup, err := latest(t.Context(), "0.14.9", transport)
			if cleanupErr := cleanup(); got.Path != "" || cleanupErr != nil {
				t.Fatalf("unexpected archive or cleanup failure %v %v", got, cleanupErr)
			}
			codes := diagnostic.Codes(err)
			if len(codes) != 1 || codes[0] != tc.reason || (tc.fault != nil && !errors.Is(err, tc.fault)) {
				t.Fatalf("wanted %s with %v, got %v %v", tc.reason, tc.fault, codes, err)
			}
		})
	}
}
