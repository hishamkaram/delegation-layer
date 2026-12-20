package gitfixture

import (
	"errors"
	"testing"
)

const MissingRef = "refs/delegate/root/workspaces/one/capture"

const DanglingPrefix = "refs/delegate/root/workspaces/one/"

// DanglingRefusal is native Git's exact refusal of ref as a dangling
// symbolic ref under LC_ALL=C.
func DanglingRefusal(ref string) string {
	return "fatal: prepare: cannot lock ref '" + ref + "': dangling symref already exists\n"
}

func RefRecord(ref, objectName, objectType, symref string) []byte {
	return []byte(ref + "\x00" + objectName + "\x00" + objectType + "\x00" + symref + "\x00\n")
}

var ErrJoinedStreamClose = errors.New("close command stdout stream")

func AssertErrorsIs(t *testing.T, err error, wants []error) {
	t.Helper()
	if len(wants) != 0 && err == nil {
		t.Fatal("operation unexpectedly succeeded")
	}
	for _, want := range wants {
		if !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	}
}
