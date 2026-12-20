package legacy

import (
	"strings"
	"testing"
	"time"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	cloauthfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/oauthfixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	cloauth "github.com/hishamkaram/delegation-layer/internal/provider/claude/oauth"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
)

func TestFinalizeLegacyPreparedProfilePreservesStoredPredicate(t *testing.T) {
	request := clrequestfixture.Request()
	arguments, inputs, err := clargs.LegacyPrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	cli := providercli.CLIInfo{Path: "/usr/local/bin/claude", SHA256: strings.Repeat("a", 64)}
	environment := clenv.Profile{RuntimeSHA256: cli.SHA256}
	native, err := cloauth.Project(cloauthfixture.Native(t, "team", time.Unix(2_000_000_000, 0).Add(time.Hour).UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: cli.Path, Version: "Claude Code 2.1.270", SHA256: cli.SHA256}, native)
	if err != nil {
		t.Fatal(err)
	}
	wantPredicate := clcontract.LegacyReference()
	plan := launch{request: request, arguments: arguments, inputs: inputs, cli: cli, environment: environment}
	prepared, err := plan.oauth(strings.Repeat("b", 64), wantPredicate, facts, time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !prepared.Plan.Predicate.Equal(wantPredicate) || prepared.Effective.Policy == nil {
		t.Fatalf("legacy profile did not preserve stored predicate and policy: %+v", prepared)
	}
}
