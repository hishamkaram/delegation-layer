package settlement_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
)

func TestSettlementCommandAcceptsExactPrepareAndConfirm(t *testing.T) {
	for _, argv := range [][]string{
		{"settle", taskids.First, "--prepare", "--json"},
		{"settle", taskids.First, "--confirm", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "--json"},
	} {
		if _, err := app.ParseArguments(argv); err != nil {
			t.Fatalf("exact maintenance-only settlement command refused: %v", err)
		}
	}
}

func TestSettlementArgumentsRejectAmbiguousOrRemoteApproval(t *testing.T) {
	for _, argv := range [][]string{
		{"settle", taskids.First},
		{"settle", taskids.First, "--prepare", "--confirm", strings.Repeat("a", 64)},
		{"settle", taskids.First, "--confirm", ""},
		{"settle", taskids.First, "--confirm", "bad"},
		{"settle", "remote:" + taskids.First, "--prepare"},
		{"settle", taskids.First, taskids.Second, "--prepare"},
	} {
		if _, err := app.ParseArguments(argv); err == nil {
			t.Fatalf("accepted ambiguous settlement: %q", argv)
		}
	}
}

func TestSettlementInspectionKindIsExplicit(t *testing.T) {
	args, err := app.ParseArguments([]string{"settle", taskids.First, "--kind", "inspection", "--prepare", "--json"})
	if err != nil || args.SettlementKind != "inspection" {
		t.Fatalf("inspection route: %+v %v", args, err)
	}
	if _, err = app.ParseArguments([]string{"settle", taskids.First, "--kind", "unknown", "--prepare"}); err == nil {
		t.Fatal("unknown target kind accepted")
	}
}
