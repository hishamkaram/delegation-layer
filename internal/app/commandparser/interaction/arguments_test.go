package interaction_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestInterspersedReadArguments(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, argv := range [][]string{
		{"--root", "/state path", "collect", id, "--watch", "2s", "--json"},
		{"collect", "--json", id, "--root=/state path", "--watch=2s"},
		{"collect", "--json", "--watch=2s", "--root=/state path", "--", id},
	} {
		a, err := commandparser.ParseArguments(argv)
		if err != nil {
			t.Fatal(err)
		}
		if a.TaskID != id || a.Root != "/state path" || a.Watch != 2*time.Second || !a.JSON {
			t.Fatalf("literal arguments changed: %+v", a)
		}
	}
}
