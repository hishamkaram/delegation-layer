package currentview

import (
	"encoding/json"
	"testing"
)

func TestCurrentExecutionObservationLegacyJSON(t *testing.T) {
	data, err := json.Marshal(CurrentExecutionObservation{Permission: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `{"permission":"read-only","effective_config":{"containment":"","approval":"","digest":""}}`
	if string(data) != legacy {
		t.Fatalf("legacy false execution JSON changed: %s", data)
	}
}
