//go:build darwin

package audittoken

import (
	"encoding/binary"
	"testing"
)

func TestDarwinAuditTokenCarriesExactPIDAndPIDVersion(t *testing.T) {
	token, err := Encode(42, 11)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != size {
		t.Fatalf("audit token size = %d, want %d", len(token), size)
	}
	if got := binary.LittleEndian.Uint32(token[5*4 : 6*4]); got != 42 {
		t.Fatalf("audit token PID = %d, want 42", got)
	}
	if got := binary.LittleEndian.Uint32(token[7*4 : 8*4]); got != 11 {
		t.Fatalf("audit token pidversion = %d, want 11", got)
	}
	for index, value := range token {
		if (index >= 5*4 && index < 6*4) || (index >= 7*4 && index < 8*4) {
			continue
		}
		if value != 0 {
			t.Fatalf("audit token byte %d = %d, want zero", index, value)
		}
	}
}
