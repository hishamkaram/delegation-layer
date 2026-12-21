package description

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func TestWorkspaceDescriptionsPreserveNonUTF8Paths(t *testing.T) {
	path := "/tmp/byte-" + string([]byte{0xff})
	value := Description{ID: "id", Path: path, CanonicalCwd: path, SourceRoot: path, EvidenceState: "retained"}
	encoded, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`\ufffd`)) || !bytes.Contains(encoded, []byte(base64.StdEncoding.EncodeToString([]byte(path)))) {
		t.Fatalf("workspace path bytes were replaced: %s", encoded)
	}
	var decoded Description
	if decodeErr := controlrecord.DecodeStrict(encoded, &decoded); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if decoded.Path != path || decoded.CanonicalCwd != path || decoded.SourceRoot != path {
		t.Fatalf("decoded workspace path changed: %+v", decoded)
	}
}

func TestWorkspaceDescriptionUTF8WireRemainsExact(t *testing.T) {
	value := Description{ID: "id", Isolation: "git-worktree", State: "retained", Path: "/tmp/path", CanonicalCwd: "/tmp/path", SourceRoot: "/tmp/source", EvidenceState: "retained"}
	encoded, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`{"id":"id","isolation":"git-worktree","state":"retained","path":"/tmp/path","canonical_cwd":"/tmp/path","source_root":"/tmp/source","source_changes_excluded":false,"evidence_state":"retained"}` + "\n")
	if !bytes.Equal(encoded, legacy) {
		t.Fatalf("UTF8 description changed its existing shape:\n%s\n%s", encoded, legacy)
	}
	var decoded Description
	if err := controlrecord.DecodeStrict([]byte(`{"id":"id","path":"/tmp/path","path_base64":"L3RtcC//","isolation":"git-worktree","state":"retained","source_changes_excluded":false,"evidence_state":"retained"}`), &decoded); err == nil {
		t.Fatal("dual path authorities accepted")
	}
}
