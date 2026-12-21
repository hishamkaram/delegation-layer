package budgetwire

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

const (
	Root = "11111111111111111111111111111111"
	Task = "22222222222222222222222222222222"
	Spec = "3333333333333333333333333333333333333333333333333333333333333333"
	Meta = "4444444444444444444444444444444444444444444444444444444444444444"
)

func AssertCanonicalBytes(t *testing.T, record any, want string) {
	t.Helper()
	got, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("canonical bytes changed:\n got %s\nwant %s", got, want)
	}
}
