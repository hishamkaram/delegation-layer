package workspacefiles

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspacefiles/internal/namefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspacefiles/internal/testsupport/pathprojection"
)

func deviceRequest(f fixture, path string) Request {
	return Request{ExpectedRoot: f.request.ExpectedRoot, Scope: Scope{Kind: DeviceScope}, Path: path}
}

func (f fixture) writeDeviceName(t *testing.T, directory, byteName, unicodeName string, data []byte) string {
	t.Helper()
	return namefixture.Write(t, directory, byteName, unicodeName, data, func(path string) {
		assertDeviceUnsupportedBytePath(t, f, path)
	})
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

func TestDeviceChildSelectorsPreserveExistingSeparatorsAndBytes(t *testing.T) {
	for _, test := range []struct{ parent, name, wanted string }{
		{"/", "etc", "/etc"},
		{"//", "etc", "//etc"},
		{"/tmp/", "name", "/tmp/name"},
		{"/tmp//", "name", "/tmp//name"},
		{"/tmp/link/../target/", "name", "/tmp/link/../target/name"},
		{"/tmp/byte\xff/", "name\xfe", "/tmp/byte\xff/name\xfe"},
		{"/tmp", "name", "/tmp/name"},
		{".", "name", "name"},
		{"", "name", "name"},
	} {
		if got := childPath(test.parent, test.name); got != test.wanted {
			t.Errorf("child selector for %q/%q = %q; wanted %q", test.parent, test.name, got, test.wanted)
		}
	}
}

func TestDeviceListRootAndTrailingSeparatorReturnExactChildSelectors(t *testing.T) {
	f := newFixture(t)
	f.writeDeviceName(t, f.path, "entry\xff", "entry-λ", []byte("value"))
	for _, parent := range []string{"/", f.path + "/"} {
		oracle, err := os.ReadDir(parent)
		must(t, err)
		if len(oracle) == 0 {
			t.Fatal("root/owned directory listing oracle unexpectedly empty")
		}
		request := deviceRequest(f, parent)
		request.Limit = 1
		result, err := Execute(t.Context(), f.root, List, request)
		must(t, err)
		if result.List == nil || len(result.List.Entries) != 1 {
			t.Fatalf("missing bounded directory page: %+v", result.List)
		}
		path, err := base64.StdEncoding.Strict().DecodeString(result.List.Entries[0].PathBase64)
		must(t, err)
		if wanted := parent + oracle[0].Name(); string(path) != wanted {
			t.Errorf("public listing changed selected parent: got %q; wanted %q", path, wanted)
		}
		pathprojection.Require(t, result.SelectedPath, result.SelectedPathBase64, parent)
	}
}

func TestDeviceReadAbsoluteSymlinkAndPagedBinary(t *testing.T) {
	f := newFixture(t)
	outside := t.TempDir()
	data := bytes.Repeat([]byte{0, 255, 1, 128, 42}, MaxReadBytes/2)
	name := f.writeDeviceName(t, outside, "hidden\xff", "hidden-λ", data)
	link := filepath.Join(f.path, "absolute")
	must(t, os.Symlink(name, link))
	request := deviceRequest(f, link)
	request.Limit = MaxReadBytes
	var rebuilt []byte
	for {
		result, err := Execute(t.Context(), f.root, Read, request)
		must(t, err)
		if result.SchemaVersion != 2 || result.SelectedPathBase64 != base64.StdEncoding.EncodeToString([]byte(link)) || result.Read.Text != nil {
			t.Fatalf("invalid device page: %+v", result)
		}
		part, err := base64.StdEncoding.Strict().DecodeString(result.Read.DataBase64)
		must(t, err)
		rebuilt = append(rebuilt, part...)
		if result.Read.EOF {
			break
		}
		request.Offset, request.ExpectedVersion = result.Read.NextOffset, result.Read.Version
	}
	if !bytes.Equal(rebuilt, data) {
		t.Fatalf("reassembled %d bytes; want %d exact bytes", len(rebuilt), len(data))
	}
	request = deviceRequest(f, "")
	request.PathBase64 = base64.StdEncoding.EncodeToString([]byte(name))
	result, err := Execute(t.Context(), f.root, Read, request)
	must(t, err)
	pathprojection.Require(t, result.SelectedPath, result.SelectedPathBase64, name)
}

func TestDeviceNativeSymlinkParentAndWorkspaceContainment(t *testing.T) {
	f := newFixture(t)
	outside := t.TempDir()
	must(t, os.Mkdir(filepath.Join(outside, "child"), 0o700))
	write(t, filepath.Join(outside, "wanted"), []byte("native parent"))
	must(t, os.Symlink(filepath.Join(outside, "child"), filepath.Join(f.path, "alias")))
	path := f.path + "/alias/../wanted"
	result, err := Execute(t.Context(), f.root, Read, deviceRequest(f, path))
	must(t, err)
	if result.Read.Text == nil || *result.Read.Text != "native parent" {
		t.Fatalf("wrong path selected: %+v", result.Read)
	}
	request := f.request
	request.RelativePath = "alias/../wanted"
	_, err = Execute(t.Context(), f.root, Read, request)
	requireCode(t, err, OutsideScope)
}

func TestDeviceSelectorsAndChangedFileAreExplicit(t *testing.T) {
	f := newFixture(t)
	for _, request := range []Request{
		deviceRequest(f, "relative"), deviceRequest(f, ""),
		{ExpectedRoot: f.request.ExpectedRoot, Scope: Scope{Kind: DeviceScope}, Path: "/", PathBase64: "Lw=="},
		{ExpectedRoot: f.request.ExpectedRoot, Scope: Scope{Kind: DeviceScope}, PathBase64: "AA=="},
		{ExpectedRoot: f.request.ExpectedRoot, Scope: Scope{Kind: DeviceScope, Directory: f.path}, Path: "/"},
	} {
		_, err := Execute(t.Context(), f.root, Read, request)
		requireCode(t, err, InvalidRequest)
	}
	path := filepath.Join(f.path, "changing")
	write(t, path, []byte("first"))
	request := deviceRequest(f, path)
	result, err := Execute(t.Context(), f.root, Read, request)
	must(t, err)
	write(t, path, []byte("second version"))
	request.ExpectedVersion = result.Read.Version
	_, err = Execute(t.Context(), f.root, Read, request)
	requireCode(t, err, Changed)
}

func TestDeviceListByteNamesAndCursorBinding(t *testing.T) {
	f := newFixture(t)
	bytePath := f.writeDeviceName(t, f.path, "b\xff", "b-λ", []byte("value"))
	for _, name := range []string{".hidden", "z"} {
		write(t, filepath.Join(f.path, name), []byte("value"))
	}
	request := deviceRequest(f, f.path)
	request.Limit = 1
	result, err := Execute(t.Context(), f.root, List, request)
	must(t, err)
	if result.List.EOF || len(result.List.Entries) != 1 || result.List.Entries[0].PathBase64 == "" || result.List.Entries[0].RelativePathBase64 != "" {
		t.Fatalf("invalid page: %+v", result.List)
	}
	request.Cursor = result.List.NextCursor
	result, err = Execute(t.Context(), f.root, List, request)
	must(t, err)
	if result.List == nil || result.List.EOF || len(result.List.Entries) != 1 || result.List.NextCursor == "" {
		t.Fatalf("byte/Unicode fixture was not a bounded middle page: %+v", result.List)
	}
	entry := result.List.Entries[0]
	pathprojection.Require(t, entry.Name, entry.NameBase64, filepath.Base(bytePath))
	pathprojection.Require(t, entry.Path, entry.PathBase64, bytePath)
	if entry.RelativePath != nil || entry.RelativePathBase64 != "" {
		t.Fatal("device entry leaked a scope-relative selector")
	}
	request.Path = t.TempDir()
	_, err = Execute(t.Context(), f.root, List, request)
	requireCode(t, err, InvalidRequest)
}

func TestDeviceReadLinuxProcEOFUsesAvailableBytes(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs observation only")
	}
	f := newFixture(t)
	request := deviceRequest(f, "/proc/cpuinfo")
	request.Limit = 1
	oracle, err := os.Open("/proc/cpuinfo")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("Linux procfs CPU information unavailable")
	}
	if errors.Is(err, os.ErrPermission) {
		_, observedErr := Execute(t.Context(), f.root, Read, request)
		requireCode(t, observedErr, PermissionDenied)
		return
	}
	must(t, err)
	info, statErr := oracle.Stat()
	var prefix [2]byte
	_, readErr := io.ReadFull(oracle, prefix[:])
	must(t, errors.Join(statErr, readErr, oracle.Close()))
	if !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatal("procfs fixture does not have the zero-size regular-file trigger")
	}
	result, err := Execute(t.Context(), f.root, Read, request)
	must(t, err)
	data, err := base64.StdEncoding.Strict().DecodeString(result.Read.DataBase64)
	must(t, err)
	if !bytes.Equal(data, prefix[:1]) || result.Read.NextOffset != 1 || result.Read.EOF {
		t.Fatalf("one-byte read claimed EOF despite independently observed next byte: %+v", result.Read)
	}
}

func TestDeviceReadEOFOrdinaryPageBoundaries(t *testing.T) {
	f := newFixture(t)
	for _, test := range []struct {
		name         string
		data, wanted []byte
		offset       int64
		limit        int
		eof          bool
	}{
		{name: "empty", limit: 1, eof: true},
		{name: "short", data: []byte("ab"), wanted: []byte("ab"), limit: 3, eof: true},
		{name: "exact", data: []byte("ab"), wanted: []byte("ab"), limit: 2, eof: true},
		{name: "more", data: []byte("abc"), wanted: []byte("ab"), limit: 2},
		{name: "offset exact", data: []byte("abc"), wanted: []byte("bc"), offset: 1, limit: 2, eof: true},
		{name: "at end", data: []byte("abc"), offset: 3, limit: 2, eof: true},
		{name: "past end", data: []byte("abc"), offset: 5, limit: 2, eof: true},
		{name: "maximum exact", data: bytes.Repeat([]byte{165}, MaxReadBytes), wanted: bytes.Repeat([]byte{165}, MaxReadBytes), limit: MaxReadBytes, eof: true},
		{name: "maximum more", data: bytes.Repeat([]byte{165}, MaxReadBytes+1), wanted: bytes.Repeat([]byte{165}, MaxReadBytes), limit: MaxReadBytes},
		{name: "default more", data: bytes.Repeat([]byte{165}, MaxReadBytes+1), wanted: bytes.Repeat([]byte{165}, MaxReadBytes)},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(f.path, test.name)
			write(t, path, test.data)
			request := deviceRequest(f, path)
			request.Offset, request.Limit = test.offset, test.limit
			result, err := Execute(t.Context(), f.root, Read, request)
			must(t, err)
			data, err := base64.StdEncoding.Strict().DecodeString(result.Read.DataBase64)
			must(t, err)
			if !bytes.Equal(data, test.wanted) || result.Read.Offset != test.offset || result.Read.NextOffset != test.offset+int64(len(test.wanted)) || result.Read.EOF != test.eof {
				t.Fatalf("ordinary range/EOF changed: %+v", result.Read)
			}
		})
	}
}
