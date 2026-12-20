package controlfixture

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func ExactEscapedValue(t *testing.T, build func(string) any) string {
	t.Helper()
	base, err := controlrecord.MarshalCanonical(build(""))
	testassert.Must(t, err)
	remaining := controlrecord.MaxControlRecordSize - len(base)
	if remaining < 2 {
		t.Fatal("control record fixture has no room for a value")
	}
	value := strings.Repeat("\"", remaining/2)
	if remaining%2 != 0 {
		value += "x"
	}
	data, err := controlrecord.MarshalCanonical(build(value))
	testassert.Must(t, err)
	if len(data) != controlrecord.MaxControlRecordSize {
		t.Fatalf("escaped control value did not reach limit: %d", len(data))
	}
	return value
}

func OversizedInputs() map[string]string {
	return map[string]string{
		"plain":        strings.Repeat("x", controlrecord.MaxControlRecordSize),
		"json-escaped": strings.Repeat("\"", controlrecord.MaxControlRecordSize/2),
	}
}

func OversizedRecord() []byte {
	return []byte(`{"request":"saved"}` + "\n" + strings.Repeat(" ", controlrecord.MaxControlRecordSize))
}
