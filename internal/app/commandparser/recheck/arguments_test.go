package recheck_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestRecheckArgumentsRequireOneTaskIDAndAllowJSONPlacement(t *testing.T) {
	id := strings.Repeat("d", 32)
	for _, argv := range [][]string{
		{"--root", "/state", "recheck", id, "--json"},
		{"recheck", "--json", id, "--root=/state"},
	} {
		a, err := commandparser.ParseArguments(argv)
		if err != nil || a.Command != "recheck" || a.TaskID != id || !a.JSON || a.Root != "/state" {
			t.Fatalf("recheck arguments: %+v %v", a, err)
		}
	}
	for _, argv := range [][]string{{"recheck"}, {"recheck", id, id}, {"recheck", "ABC"}} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Fatalf("invalid recheck arguments accepted: %v", argv)
		}
	}
}
