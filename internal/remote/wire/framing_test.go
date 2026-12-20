package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func TestFramingRejectsOversizeBeforePayloadRead(t *testing.T) {
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], protocol.MaxControlBytes+1)
	f := Framer{Reader: bytes.NewReader(header[:])}
	var request protocol.Request
	if err := f.ReadControl(&request); !errors.Is(err, protocol.ErrProtocol) {
		t.Fatalf("error=%v", err)
	}
}

func TestFramingBriefAndStrictRequest(t *testing.T) {
	intent := remotetest.BriefIntent()
	var stream bytes.Buffer
	f := Framer{Reader: &stream, Writer: &stream}
	request := protocol.Request{Version: 1, Operation: protocol.Admit, Intent: &intent, Data: []byte("hello")}
	if err := f.WriteRequest(request); err != nil {
		t.Fatal(err)
	}
	got, err := f.ReadRequest()
	if err != nil || !bytes.Equal(got.Data, request.Data) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if err = f.WriteControl(struct {
		Unknown bool `json:"unknown"`
	}{true}); err != nil {
		t.Fatal(err)
	}
	if err = f.ReadControl(&got); !errors.Is(err, protocol.ErrProtocol) {
		t.Fatalf("unknown field accepted: %v", err)
	}
}

func TestManifestLargerThanControlFrameUsesBoundedDataFrames(t *testing.T) {
	manifest := filemanifest.Manifest{}
	for index := 0; index < 8000; index++ {
		manifest.Entries = append(manifest.Entries, filemanifest.Entry{Path: fmt.Sprintf("%s/file-%05d", strings.Repeat("a", 80), index), SHA256: strings.Repeat("b", 64)})
	}
	var stream bytes.Buffer
	f := Framer{Reader: &stream, Writer: &stream}
	request := protocol.Request{Version: 1, Operation: protocol.StageBegin, Manifest: &manifest}
	if err := f.WriteRequest(request); err != nil {
		t.Fatal(err)
	}
	if stream.Len() <= protocol.MaxControlBytes {
		t.Fatal("fixture did not exceed control frame")
	}
	got, err := f.ReadRequest()
	if err != nil {
		t.Fatal(err)
	}
	if got.Manifest == nil || len(got.Manifest.Entries) != 8000 {
		t.Fatal("manifest entries lost")
	}
}

func TestWireRootIdentityGainsEndpointOnlyAtOrigin(t *testing.T) {
	wire := protocol.Response{Version: 1, Identity: protocol.Identity{Root: "/remote/state", RootID: strings.Repeat("a", 32)}}
	var stream bytes.Buffer
	f := Framer{Reader: &stream, Writer: &stream}
	if err := f.WriteResponse(wire); err != nil {
		t.Fatal(err)
	}
	response, err := f.ReadResponse()
	if err != nil {
		t.Fatal(err)
	}
	if err = response.Validate(); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("unauthenticated endpoint accepted: %v", err)
	}
	response.Identity.Host = "remote"
	response.Identity.Port = 22
	response.Identity.User = "runner"
	response.Identity.HostKey = "SHA256:key"
	if err = response.Validate(); err != nil {
		t.Fatal(err)
	}
}
