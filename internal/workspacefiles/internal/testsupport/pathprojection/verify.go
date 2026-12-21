package pathprojection

import (
	"encoding/base64"
	"testing"
	"unicode/utf8"
)

func Require(t *testing.T, text *string, encoded, wanted string) {
	t.Helper()
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != wanted {
		t.Fatalf("byte selector = %q; wanted exact fixture %q", decoded, wanted)
	}
	if utf8.ValidString(wanted) {
		if text == nil || *text != wanted {
			t.Fatal("valid Unicode path lost or changed its text projection")
		}
	} else if text != nil {
		t.Fatal("non-UTF-8 selector acquired a lossy text projection")
	}
}
