package incarnation

import (
	"testing"
)

func TestProcessIdentityTokensMatchCheckedDarwinLegacyTimestamp(t *testing.T) {
	if !Matches("darwin-v2:10:20:7", "darwin:10:20") {
		t.Fatal("v2 Darwin identity did not match its checked legacy timestamp")
	}
	if !Matches("darwin:10:20", "darwin-v2:10:20:7") {
		t.Fatal("legacy Darwin identity did not match its checked v2 timestamp")
	}
	if Matches("darwin-v2:10:21:7", "darwin:10:20") {
		t.Fatal("different Darwin timestamps were accepted")
	}
	if !Matches("darwin-v2:10:20:7", "darwin-v2:11:21:7") {
		t.Fatal("stable Darwin uniqueid did not survive a timestamp change")
	}
	if Matches("darwin-v2:10:20:7", "darwin-v2:10:20:8") {
		t.Fatal("different Darwin uniqueids were accepted")
	}
	if Matches("darwin-v2:10:20:not-a-number", "darwin-v2:10:20:not-a-number") {
		t.Fatal("malformed Darwin v2 identity was accepted")
	}
}
