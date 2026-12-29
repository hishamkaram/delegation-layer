package reason_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/reason"
)

func TestBoundKeepsShortReasonsAndCutsLongOnes(t *testing.T) {
	short := `answer for "color" <is> not offered`
	if got, err := reason.Bound(short); err != nil || got != short {
		t.Fatalf("short reason = %q, %v", got, err)
	}
	for _, text := range []string{strings.Repeat("x", 129), strings.Repeat("<", 4096), strings.Repeat("م", 300), strings.Repeat("\xffx", 300), strings.Repeat("\x01", 300)} {
		got, err := reason.Bound(text)
		if err != nil || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
			t.Fatalf("cut reason = %q, %v", got, err)
		}
		data, err := json.Marshal(got)
		if err != nil || len(data)-2 > reason.MaxBytes || len(data)-2 < reason.MaxBytes-6 {
			t.Fatalf("cut reason takes %d bytes as JSON, %v", len(data)-2, err)
		}
	}
}
