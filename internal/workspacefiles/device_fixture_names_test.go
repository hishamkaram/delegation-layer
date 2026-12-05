package workspacefiles

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unicode/utf8"
)

// Prefer real byte names on every filesystem that accepts them. Only an
// observed EILSEQ refusal selects the explicit, normalization-stable UTF-8 name.
func writeDeviceFixtureName(t *testing.T, f fixture, directory, byteName, unicodeName string, data []byte) string {
	t.Helper()
	bytePath, unicodePath := filepath.Join(directory, byteName), filepath.Join(directory, unicodeName)
	if utf8.ValidString(bytePath) || !utf8.ValidString(unicodePath) {
		t.Fatal("filename fixture lost its byte/Unicode distinction")
	}
	created, err := deviceFixtureCreatedPath(bytePath, unicodePath, os.WriteFile(bytePath, data, 0o600))
	must(t, err)
	if created == bytePath {
		t.Log("filesystem accepted the real non-UTF-8 filename")
		return created
	}
	t.Log("filesystem refused the non-UTF-8 filename with EILSEQ; exercising exact Unicode projection")
	assertDeviceUnsupportedBytePath(t, f, bytePath)
	write(t, unicodePath, data)
	return created
}

func deviceFixtureCreatedPath(bytePath, unicodePath string, createErr error) (string, error) {
	if createErr == nil {
		return bytePath, nil
	}
	// os.WriteFile's PathError may wrap EILSEQ. Joined or unrelated faults do
	// not establish this capability partition and must remain fatal to setup.
	cause := createErr
	for errors.Unwrap(cause) != nil {
		cause = errors.Unwrap(cause)
	}
	var joined interface{ Unwrap() []error }
	if errors.As(cause, &joined) {
		return "", createErr
	}
	var errno syscall.Errno
	if errors.As(cause, &errno) && errors.Is(errno, syscall.EILSEQ) {
		return unicodePath, nil
	}
	return "", createErr
}

func assertDeviceUnsupportedBytePath(t *testing.T, f fixture, path string) {
	t.Helper()
	_, oracleErr := os.Stat(path)
	var nativeError *os.PathError
	if !errors.As(oracleErr, &nativeError) || nativeError.Err == nil {
		t.Fatalf("unsupported filename has no independent OS refusal: %v", oracleErr)
	}
	request := deviceRequest(f, "")
	request.PathBase64 = base64.StdEncoding.EncodeToString([]byte(path))
	result, err := Execute(t.Context(), f.root, Read, request)
	var observed *Error
	if !errors.As(err, &observed) || !errors.Is(err, nativeError.Err) || observed.Code == InvalidRequest {
		t.Fatalf("byte selector did not preserve the independently observed OS refusal: %v", err)
	}
	if result.SchemaVersion != 0 || result.Read != nil || result.SelectedPath != nil || result.SelectedPathBase64 != "" {
		t.Fatal("refused OS path released partial filesystem data")
	}
}

func assertDevicePathProjection(t *testing.T, text *string, encoded, wanted string) {
	t.Helper()
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	must(t, err)
	if string(decoded) != wanted {
		t.Fatalf("byte selector = %q; wanted exact fixture %q", decoded, wanted)
	}
	if utf8.ValidString(wanted) {
		if text == nil || *text != wanted {
			t.Fatal("valid Unicode path lost or changed its text projection")
		}
	} else if text != nil {
		t.Fatal("non-UTF-8 selector acquired a lossy text projection")
	}
}

func TestDeviceFixtureNameFallbackRequiresExactIllegalByteSequence(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"accepted", nil, "/fixture/name\xff"},
		{"illegal bytes", syscall.EILSEQ, "/fixture/name-λ"},
		{"OS path wrapper", &os.PathError{Op: "open", Path: "/fixture/name\xff", Err: syscall.EILSEQ}, "/fixture/name-λ"},
		{"permission", syscall.EACCES, ""},
		{"absent parent", syscall.ENOENT, ""},
		{"other capability", syscall.ENOTSUP, ""},
		{"joined unrelated fault", errors.Join(syscall.EILSEQ, syscall.EACCES), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := deviceFixtureCreatedPath("/fixture/name\xff", "/fixture/name-λ", test.err)
			if got != test.want || (test.want == "" && !errors.Is(err, test.err)) || (test.want != "" && err != nil) {
				t.Fatalf("fixture fallback changed error or filename: %q, %v", got, err)
			}
		})
	}
}

func TestDeviceByteSelectorCodecIsIndependentOfFilesystemNameSupport(t *testing.T) {
	const path = "/fixture/name\xff"
	request := Request{Scope: Scope{Kind: DeviceScope}, Path: path}
	_, err := deviceRequestPath(request)
	requireCode(t, err, InvalidRequest)
	request.Path, request.PathBase64 = "", base64.StdEncoding.EncodeToString([]byte(path))
	decoded, err := deviceRequestPath(request)
	must(t, err)
	if decoded != path {
		t.Fatal("canonical base64 selector changed unsupported filename bytes")
	}
	request.PathBase64 += "\n"
	_, err = deviceRequestPath(request)
	requireCode(t, err, InvalidRequest)
}
