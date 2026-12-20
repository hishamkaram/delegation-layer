package shape

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestMalformedOmissionOptionStillRequiresField(t *testing.T) {
	type requiredStringJSON struct {
		Count int `json:"count,string"`
	}
	// Malformed tag text is metadata under test, not a maintained Go schema.
	field := reflect.TypeFor[requiredStringJSON]().Field(0)
	field.Tag = reflect.StructTag(`json:"count,omit_zero"`)
	if err := validateJSONField(map[string]json.RawMessage{}, field); err == nil || err.Error() != `missing required JSON field "count"` {
		t.Fatalf("misspelled omission option waived a required field: %v", err)
	}
}
