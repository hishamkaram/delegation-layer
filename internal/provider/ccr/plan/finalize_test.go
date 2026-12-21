package plan

import (
	"strings"
	"testing"

	ccrargs "github.com/hishamkaram/delegation-layer/internal/provider/ccr/arguments"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
)

func TestFinalizeRequiresRuntimeFacts(t *testing.T) {
	request := requestfixture.Request()
	cli := providercli.CLIInfo{Path: "/usr/bin/ccr", SHA256: strings.Repeat("d", 64)}
	args, permission, err := ccrargs.ForPreparation(request, ccrcontract.ResumeRoutePreparation)
	if err != nil {
		t.Fatal(err)
	}
	facts, factsErr := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: cli.Path, SHA256: cli.SHA256, Version: "ccr changed-build"}, nil)
	if factsErr != nil {
		t.Fatal(factsErr)
	}
	profile, finalErr := Finalize(request, args, permission, cli, []string{"HOME=/home/test"}, []string{"/tmp"}, ccrcontract.Reference(request.Mode), facts)
	if finalErr != nil {
		t.Fatal(finalErr)
	}
	if profile.Plan.Predicate.Adapter != ccrcontract.Provider || profile.Effective.Approval != "plan" || len(profile.Plan.InputFiles) != 0 {
		t.Fatalf("profile=%+v", profile)
	}
}
