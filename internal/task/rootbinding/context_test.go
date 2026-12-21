package rootbinding

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestConnectorRootTokenOriginalCanonicalPreimage(t *testing.T) {
	// This literal specifies the original field order and final newline, without
	// calling the production serializer to build the expected preimage.
	preimage := []byte("{\"version\":1,\"root_id\":\"00112233445566778899aabbccddeeff\",\"device\":7,\"inode\":11}\n")
	digest := sha256.Sum256(preimage)
	actual, err := ConnectorRootToken("00112233445566778899aabbccddeeff", RootContextCoordinates{Device: 7, Inode: 11})
	if err != nil {
		t.Fatal(err)
	}
	if expected := hex.EncodeToString(digest[:]); actual != expected {
		t.Fatalf("v1 token changed: got %s, want %s", actual, expected)
	}
}
