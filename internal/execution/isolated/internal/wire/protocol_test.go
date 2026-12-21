package wire

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
)

func TestNativeCommandFramePreservesTypedIdentity(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "project with spaces")
	want := nativeTestRequest(filepath.Join(t.TempDir(), "git"), directory, []string{"git", "-C", directory, "rev-parse", "--show-toplevel"})
	var frame bytes.Buffer
	if err := Write(&frame, want); err != nil {
		t.Fatal(err)
	}
	got, err := Read[Request](&frame)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("transport changed command identity: %+v, %v", got, err)
	}
	if err := Validate(got); err != nil {
		t.Fatal(err)
	}
}

func TestNativeCommandFramePreservesNativeBytes(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "project-\xff")
	executable, arguments := filepath.Join(directory, "git-\xfe"), []string{"git", "", "literal-\xfd"}
	want := nativeTestRequest(executable, directory, arguments)
	var frame bytes.Buffer
	if err := Write(&frame, want); err != nil {
		t.Fatal(err)
	}
	got, err := Read[Request](&frame)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("transport changed native path or argument bytes: %v", err)
	}
	identity, err := Decode(got)
	if err != nil || identity.Executable != executable || identity.Directory != directory || !reflect.DeepEqual(identity.Arguments, arguments) {
		t.Fatalf("decoding changed native identity: %+v, %v", identity, err)
	}
}

func nativeTestRequest(executable, directory string, arguments []string) Request {
	encoded := make([]string, len(arguments))
	for index, argument := range arguments {
		encoded[index] = base64.StdEncoding.EncodeToString([]byte(argument))
	}
	return Request{ID: "0123456789abcdef0123456789abcdef", ExecutableBase64: base64.StdEncoding.EncodeToString([]byte(executable)), ArgumentsBase64: encoded, DirectoryBase64: base64.StdEncoding.EncodeToString([]byte(directory)), Deadline: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).Format(time.RFC3339Nano)}
}

func TestNativeCommandRejectsInvalidEncodingAndDecodedIdentity(t *testing.T) {
	root := t.TempDir()
	for _, edit := range []func(*Request){
		func(r *Request) { r.ExecutableBase64 = "!" },
		func(r *Request) { r.DirectoryBase64 = "!" },
		func(r *Request) { r.ArgumentsBase64 = []string{"!"} },
		func(r *Request) {
			r.ExecutableBase64 = base64.StdEncoding.EncodeToString([]byte("relative"))
		},
		func(r *Request) {
			r.DirectoryBase64 = base64.StdEncoding.EncodeToString([]byte(filepath.Join(root, "nul\x00")))
		},
		func(r *Request) {
			r.ArgumentsBase64 = []string{base64.StdEncoding.EncodeToString([]byte("nul\x00"))}
		},
		func(r *Request) { r.ArgumentsBase64 = nil },
	} {
		request := nativeTestRequest(filepath.Join(root, "executable"), filepath.Join(root, "directory"), []string{"command"})
		edit(&request)
		if _, err := Decode(request); err == nil {
			t.Fatal("invalid encoded native command accepted")
		}
	}
}

func TestNativeCommandFrameRejectsInvalidBoundary(t *testing.T) {
	for _, data := range [][]byte{nil, {0, 0, 0, 0}, {0, 0, 0, 3, '{'}} {
		_, err := Read[Request](bytes.NewReader(data))
		if err == nil {
			t.Fatalf("truncated or empty frame accepted: %q", data)
		}
	}
	var oversized [4]byte
	binary.BigEndian.PutUint32(oversized[:], uint32(controlrecord.MaxControlRecordSize+1))
	if _, err := Read[Request](bytes.NewReader(oversized[:])); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized frame: %v", err)
	}
	var frame bytes.Buffer
	if err := Write(&frame, receipt.Result{ExitCode: 0, Exited: true}); err != nil {
		t.Fatal(err)
	}
	frame.Truncate(frame.Len() - 1)
	if _, err := Read[receipt.Result](&frame); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated payload: %v", err)
	}
}

func TestNativeCommandUnlimitedRequiresExplicitNonconflictingMarker(t *testing.T) {
	root := t.TempDir()
	request := nativeTestRequest(filepath.Join(root, "command"), root, []string{"command"})
	request.Deadline = ""
	if err := Validate(request); err == nil {
		t.Fatal("absent deadline implicitly authorized unlimited work")
	}
	request.Unlimited = true
	identity, err := Decode(request)
	if err != nil || !identity.Unlimited || !identity.Deadline.IsZero() {
		t.Fatalf("explicit unlimited identity failed: %+v, %v", identity, err)
	}
	request.Deadline = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	if err = Validate(request); err == nil {
		t.Fatal("conflicting finite and unlimited limits were accepted")
	}
}
