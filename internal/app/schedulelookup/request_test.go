package schedulelookup_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"
)

func TestScheduleQueryArgumentsRejectInvalidRequests(t *testing.T) {
	id := strings.Repeat("b", 32)
	for _, argv := range [][]string{
		{"history"},
		{"history", id, id},
		{"execution"},
		{"execution", id, id},
		{"history", id, "--after", id},
		{"execution", id, "--before", "2026-10-31T00:00:00Z"},
		{"execution", id, "--watch", "1s"},
		{"history", id, "--limit", "1", "--limit", "2"},
	} {
		if _, err := app.ParseArguments(append([]string{"schedule"}, argv...)); err == nil {
			t.Errorf("accepted invalid argv: %v", argv)
		}
	}
	for _, argv := range [][]string{
		{"history", id, "--before", "yesterday"},
		{"history", id, "--before", "0001-01-01T00:00:00Z"},
		{"history", id, "--limit", "0"},
		{"history", id, "--limit", "101"},
		{"history", "invalid"},
		{"execution", "invalid"},
	} {
		args, err := app.ParseArguments(append([]string{"schedule"}, argv...))
		if err == nil {
			err = schedulelookup.Validate(args.Values)
		}
		if err == nil {
			t.Errorf("accepted invalid query: %v", argv)
		}
	}
}
