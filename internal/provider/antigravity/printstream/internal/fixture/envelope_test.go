package fixture

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestEnvelopeKeepsExplicitEmptyDiagnostic(t *testing.T) {
	var got struct {
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(WithError("conversation", "ERROR", ""), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error == nil || *got.Error != "" {
		t.Fatal("expected an explicit empty error string")
	}
}

func TestEnvelopeRetainsPartialResponse(t *testing.T) {
	got := WithResponse("conversation", "SUCCESS", []byte(`"partial`), "")
	if !bytes.HasSuffix(got, []byte(`,"response":"partial}`)) {
		t.Fatalf("incomplete response changed: %s", got)
	}
}
