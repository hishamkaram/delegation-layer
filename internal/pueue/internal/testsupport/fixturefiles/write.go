package fixturefiles

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func WriteRecord(t *testing.T, path string, record any) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	WriteBytes(t, path, data)
}

func WriteBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
