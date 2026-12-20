package checkpoint

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func TestCheckpointDescriptionPreservesNonUTF8Paths(t *testing.T) {
	path := "/tmp/byte-" + string([]byte{0xff})
	checkpoint := CheckpointDescription{ID: "id", Cwd: path}
	encoded, err := controlrecord.MarshalCanonical(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	var decodedCheckpoint CheckpointDescription
	if err := controlrecord.DecodeStrict(encoded, &decodedCheckpoint); err != nil {
		t.Fatal(err)
	}
	if decodedCheckpoint.Cwd != path {
		t.Fatal("checkpoint path bytes changed")
	}
}
