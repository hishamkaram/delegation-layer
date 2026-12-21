package profilefixture

import (
	"testing"
)

func RequireAppTest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
