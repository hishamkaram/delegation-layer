//go:build darwin

package procargs

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procargstest"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
)

func TestDarwinProcessEnvironmentContainsScopeMarkerOnlyInEnvironment(t *testing.T) {
	expected := scopeenv.Key + "=pg:" + strings.Repeat("e", 32)
	argumentOnly := procargstest.Record([]string{"provider", expected}, []string{"OTHER=value"})
	marked, err := Contains(argumentOnly, expected)
	if err != nil {
		t.Fatal(err)
	}
	if marked {
		t.Fatal("argument text was accepted as an environment marker")
	}

	environment := procargstest.Record([]string{"provider", "task"}, []string{"OTHER=value", expected})
	marked, err = Contains(environment, expected)
	if err != nil {
		t.Fatal(err)
	}
	if !marked {
		t.Fatal("exact environment marker was not found")
	}
}

func TestDarwinProcessEnvironmentRejectsMalformedRecords(t *testing.T) {
	expected := scopeenv.Key + "=pg:" + strings.Repeat("f", 32)
	cases := [][]byte{
		{1, 2, 3},
		append([]byte{1, 0, 0, 0}, []byte("unterminated")...),
		procargstest.WithTail(2, "/bin/provider\x00\x00provider\x00"),
		procargstest.WithTail(1, "/bin/provider\x00\x00provider\x00"+expected),
	}
	for index, data := range cases {
		if _, err := Contains(data, expected); err == nil {
			t.Fatalf("malformed case %d was accepted", index)
		}
	}
}
