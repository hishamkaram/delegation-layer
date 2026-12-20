package admission_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestAutoPreflightAndContinueArguments(t *testing.T) {
	auto, err := commandparser.ParseArguments([]string{
		"dispatch", "--budget", "1m", "--auto", "--brief", "/brief", "--cwd", "/workspace", "--json",
	})
	if err != nil || !auto.Auto || auto.Provider != "" {
		t.Fatalf("automatic dispatch arguments: %+v %v", auto, err)
	}
	preflight, err := commandparser.ParseArguments([]string{
		"preflight", "--provider", "example:run", "--cwd", "/workspace", "--budget", "2m", "--json",
	})
	if err != nil || preflight.Provider != "example:run" || preflight.Config.Budget != "2m" {
		t.Fatalf("preflight arguments: %+v %v", preflight, err)
	}
	id := strings.Repeat("c", 32)
	continuation, err := commandparser.ParseArguments([]string{
		"continue", "--task", id, "--brief", "/follow-up", "--budget", "5m", "--json",
	})
	if err != nil || continuation.TaskID != id || continuation.Brief != "/follow-up" || continuation.Config.Budget != "5m" {
		t.Fatalf("continuation arguments: %+v %v", continuation, err)
	}
}
