package remoteview

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/watch"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func TestRemoteEnvelopeInspectorRejectsMalformedKnownFields(t *testing.T) {
	// Watch decisions require the same full envelope contract as ordinary CLI
	// decoding. A decoder of only pending/status would accept these malformed
	// authority and evidence fields and continue polling an invalid response.
	responseType := reflect.TypeFor[controlresponse.Envelope]()
	for i := 0; i < responseType.NumField(); i++ {
		field := responseType.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue // Another device never sends it, so it has no malformed form.
		}
		t.Run(name, func(t *testing.T) {
			kind := field.Type.Kind()
			if kind == reflect.Pointer {
				kind = field.Type.Elem().Kind()
			}
			malformed, known := map[reflect.Kind]json.RawMessage{
				reflect.String: json.RawMessage(`{}`),
				reflect.Struct: json.RawMessage(`false`),
				reflect.Slice:  json.RawMessage(`false`),
				reflect.Int:    json.RawMessage(`"invalid"`),
				reflect.Uint64: json.RawMessage(`"invalid"`),
				reflect.Bool:   json.RawMessage(`"invalid"`),
			}[kind]
			if !known {
				t.Fatalf("add malformed boundary fixture for %s: %s", name, field.Type)
			}
			fields := map[string]json.RawMessage{"pending": json.RawMessage(`{"kind":"publication"}`), name: malformed}
			data, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if facts, decodeErr := (Inspector{}).Inspect(data); decodeErr == nil {
				t.Fatalf("malformed %s accepted as watch facts: %+v", name, facts)
			}
		})
	}
}

func TestRemoteEnvelopeInspectorProjectsWatchFacts(t *testing.T) {
	for _, test := range []struct {
		name, data string
		want       watch.Facts
	}{
		{"pending", `{"pending":{"kind":"publication"}}`, watch.Facts{Pending: true}},
		{"terminal", `{"outcome":{},"pending":{"kind":"publication"}}`, watch.Facts{Outcome: true, Pending: true}},
		{"error", `{"error":"failed"}`, watch.Facts{Error: true}},
		{"timeout", `{"status":"timed_out"}`, watch.Facts{TimedOut: true}},
		{"interruption", `{"status":"interrupted"}`, watch.Facts{Interrupted: true}},
		{"events", `{"events":[{}]}`, watch.Facts{Events: true}},
		{"interaction", `{"interaction":{"closed":true,"pending_requests":[{}]}}`, watch.Facts{InteractionClosed: true}},
		{"open_question", `{"interaction":{"closed":false,"pending_requests":[{}]}}`, watch.Facts{InteractionPending: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			facts, err := (Inspector{}).Inspect([]byte(test.data))
			if err != nil || facts != test.want {
				t.Fatalf("facts=%+v want=%+v err=%v", facts, test.want, err)
			}
		})
	}
}
