package rootrecord

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestStrictJSONDecoding(t *testing.T) {
	validJSON := []byte(`{"schema_version":1,"root_id":"0123456789abcdef0123456789abcdef","created_at":"2026-09-13T00:00:00Z"}`)
	var rec RootRecord
	if err := controlrecord.DecodeStrict(validJSON, &rec); err != nil {
		t.Fatalf("unexpected error decoding valid JSON: %v", err)
	}
	if rec.SchemaVersion != 1 {
		t.Errorf("expected SchemaVersion 1, got %d", rec.SchemaVersion)
	}

	// 1. Duplicate keys
	dupJSON := []byte(`{"schema_version":1,"root_id":"a","root_id":"b"}`)
	if err := controlrecord.DecodeStrict(dupJSON, &rec); !errors.Is(err, controlrecord.ErrDuplicateKey) {
		t.Errorf("expected ErrDuplicateKey, got: %v", err)
	}

	// 2. Trailing JSON
	trailingJSON := []byte(`{"schema_version":1,"root_id":"a","created_at":"now"} trailing`)
	if err := controlrecord.DecodeStrict(trailingJSON, &rec); !errors.Is(err, controlrecord.ErrTrailingJSON) {
		t.Errorf("expected ErrTrailingJSON, got: %v", err)
	}

	// 3. Unknown field
	unknownFieldJSON := []byte(`{"schema_version":1,"root_id":"a","created_at":"now","unknown_field":true}`)
	if err := controlrecord.DecodeStrict(unknownFieldJSON, &rec); err == nil {
		t.Errorf("expected error for unknown field, got nil")
	}

	// 4. Oversized control record (> 1 MiB)
	hugeData := bytes.Repeat([]byte("a"), controlrecord.MaxControlRecordSize+1)
	hugeJSON := append([]byte(`{"data":"`), append(hugeData, []byte(`"}`)...)...)
	if err := controlrecord.DecodeStrict(hugeJSON, &rec); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Errorf("expected ErrControlRecordTooBig, got: %v", err)
	}
}

func TestCanonicalJSONMarshal(t *testing.T) {
	rec := RootRecord{
		SchemaVersion: 1,
		RootID:        "0123456789abcdef0123456789abcdef",
		CreatedAt:     "2026-09-13T00:00:00Z",
	}
	data, err := controlrecord.MarshalCanonical(rec)
	if err != nil {
		t.Fatalf("unexpected error marshaling canonical JSON: %v", err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Errorf("expected newline suffix in canonical JSON")
	}
	digest := taskdigest.ComputeSHA256(data)
	if len(digest) != 64 {
		t.Errorf("expected 64-char sha256 digest, got %d", len(digest))
	}
}
