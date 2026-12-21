package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	clselection "github.com/hishamkaram/delegation-layer/internal/provider/claude/selection"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestFinalizeNativePreparedProfileUsesRuntimeFacts(t *testing.T) {
	request := clrequestfixture.Request()
	arguments, inputs, err := clargs.PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	cli := providercli.CLIInfo{Path: "/usr/local/bin/claude", SHA256: strings.Repeat("a", 64)}
	environment := clenv.Profile{
		RuntimeSHA256: cli.SHA256,
		WritableRoots: []string{"/home/test/.claude"},
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: cli.Path,
		Version:    "Claude Code 99.7.3",
		SHA256:     cli.SHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := finalizeNativePreparedProfileWithContract(request, arguments, inputs, cli, environment, strings.Repeat("b", 64), json.RawMessage(facts), time.Unix(2_000_000_000, 0), clselection.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.ObservedVersion != "Claude Code 99.7.3" || prepared.Effective.Approval != "plan" || prepared.Effective.Policy == nil || prepared.Effective.Policy.ProfileRevision != providernative.NativeProfileRevision || len(prepared.Effective.Policy.Sources) != 0 || len(prepared.Plan.InputFiles) != 0 {
		t.Fatalf("native runtime facts were not finalized: %+v", prepared)
	}
}

func TestFinalizeHistoricalNativePreparedProfilePreservesRecordedContract(t *testing.T) {
	request := clrequestfixture.Request()
	arguments, inputs, err := clargs.HistoricalNativePrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	cli := providercli.CLIInfo{Path: "/usr/local/bin/claude", SHA256: strings.Repeat("a", 64)}
	environment := clenv.Profile{
		RuntimeSHA256: cli.SHA256,
		WritableRoots: []string{"/home/test/.claude"},
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: cli.Path,
		Version:    "Claude Code 2.1.270",
		SHA256:     cli.SHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := finalizeNativePreparedProfileWithContract(request, arguments, inputs, cli, environment, strings.Repeat("b", 64), json.RawMessage(facts), time.Unix(2_000_000_000, 0), clselection.Options{
		PermissionMode:     "dontAsk",
		PredicateReference: clcontract.LegacyNativeReferenceForMode(clcontract.Mode),
	})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Effective.Approval != "dontAsk" || !prepared.Plan.Predicate.Equal(clcontract.LegacyNativeReferenceForMode(clcontract.Mode)) {
		t.Fatalf("historical native contract changed: %+v", prepared)
	}
}

func TestExistingNativeReadOnlyReconstructsRecordedLaunchContract(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	claude := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claude, []byte("fixture executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	cli, err := providercli.LocateCLIPath(claude)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", binDir)
	request := clrequestfixture.Request()
	request.CanonicalCwd = filepath.Join(home, "workspace")
	meta := taskmeta.MetaRecord{
		Environment: []string{"HOME=" + home, "PATH=" + binDir, "XDG_CONFIG_HOME=relative"},
		Predicate:   clcontract.LegacyNativeReferenceForMode(clcontract.Mode),
		EffectiveConfig: effectivepolicy.EffectiveConfig{
			Approval: "dontAsk",
			Policy: &effectivepolicy.PolicyDetails{
				ProfileRevision: providernative.NativeProfileRevision,
				WritableRoots:   []string{"/tmp", filepath.Join(home, ".claude")},
			},
		},
	}
	slices.Sort(meta.EffectiveConfig.Policy.WritableRoots)
	candidate, err := PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	clprofilefixture.RequireRuntimeProbeDefinition(t, candidate.Inspection, []string{
		"--print", "--input-format", "--output-format", "--verbose",
		"--permission-mode", "--permission-prompts", "--resume", "--session-id",
	})
	if !slices.Contains(candidate.Inspection.Environment, "XDG_CONFIG_HOME=relative") {
		t.Fatalf("historical environment was not retained: %q", candidate.Inspection.Environment)
	}
	if !slices.Contains(candidate.WritableRoots, "/tmp") || !slices.Equal(candidate.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots) {
		t.Fatalf("recorded roots changed: got=%q want=%q", candidate.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots)
	}
	if !slices.Contains(candidate.Inspection.Environment, "HOME="+home) {
		t.Fatalf("recorded HOME was not used: %q", candidate.Inspection.Environment)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: cli.Path, SHA256: cli.SHA256, Version: "Claude Code 2.1.270"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if profile.Effective.Approval != "dontAsk" || !profile.Plan.Predicate.Equal(clcontract.LegacyNativeReferenceForMode(clcontract.Mode)) {
		t.Fatalf("recorded native contract changed: %+v", profile)
	}
}

func TestFinalizeNativeWorkspaceWriteUsesBypassPermissions(t *testing.T) {
	request := clrequestfixture.Request()
	request.Mode = clcontract.WorkspaceWriteMode
	request.RequestedConfig.Permission = clcontract.WorkspaceWriteMode
	arguments, inputs, err := clargs.PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(arguments, "bypassPermissions") || slices.Contains(arguments, "acceptEdits") {
		t.Fatalf("workspace-write native argv=%q", arguments)
	}
	cli := providercli.CLIInfo{Path: "/usr/local/bin/claude", SHA256: strings.Repeat("a", 64)}
	environment := clenv.Profile{RuntimeSHA256: cli.SHA256, WritableRoots: []string{"/home/test/.claude"}}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: cli.Path, Version: "Claude Code 99.7.3", SHA256: cli.SHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := finalizeNativePreparedProfileWithContract(request, arguments, inputs, cli, environment, strings.Repeat("b", 64), json.RawMessage(facts), time.Unix(2_000_000_000, 0), clselection.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Effective.Approval != "bypassPermissions" || !prepared.Plan.Predicate.Equal(clcontract.WorkspaceWriteReference()) {
		t.Fatalf("workspace-write native contract=%+v", prepared)
	}
}

func TestExistingNativeWorkspaceWriteReconstructsAcceptEditsContract(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	claude := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claude, []byte("fixture executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	cli, err := providercli.LocateCLIPath(claude)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", binDir)
	request := clrequestfixture.Request()
	request.Mode = clcontract.WorkspaceWriteMode
	request.CanonicalCwd = filepath.Join(home, "workspace")
	request.RequestedConfig.Permission = clcontract.WorkspaceWriteMode
	wantPredicate := clcontract.LegacyNativeReferenceForMode(clcontract.WorkspaceWriteMode)
	meta := taskmeta.MetaRecord{
		Environment: []string{"HOME=" + home, "PATH=" + binDir, "XDG_CONFIG_HOME=relative"},
		Approval:    "acceptEdits",
		Predicate:   wantPredicate,
		EffectiveConfig: effectivepolicy.EffectiveConfig{
			Approval: "acceptEdits",
			Policy: &effectivepolicy.PolicyDetails{
				ProfileRevision: providernative.NativeProfileRevision,
				WritableRoots:   []string{"/tmp", filepath.Join(home, ".claude")},
			},
		},
	}
	slices.Sort(meta.EffectiveConfig.Policy.WritableRoots)
	candidate, err := PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	clprofilefixture.RequireRuntimeProbeDefinition(t, candidate.Inspection, []string{
		"--print", "--input-format", "--output-format", "--verbose",
		"--permission-mode", "--permission-prompts", "--resume", "--session-id",
	})
	if !slices.Contains(candidate.Inspection.Environment, "XDG_CONFIG_HOME=relative") {
		t.Fatalf("historical environment was not retained: %q", candidate.Inspection.Environment)
	}
	if !slices.Equal(candidate.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots) {
		t.Fatalf("recorded roots changed: got=%q want=%q", candidate.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots)
	}
	if !slices.Contains(candidate.Inspection.Environment, "HOME="+home) {
		t.Fatalf("recorded HOME was not used: %q", candidate.Inspection.Environment)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: cli.Path, SHA256: cli.SHA256, Version: "Claude Code 2.1.270"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if profile.Effective.Approval != "acceptEdits" || !profile.Plan.Predicate.Equal(wantPredicate) {
		t.Fatalf("recorded workspace-write contract changed: %+v", profile)
	}
	if !slices.Contains(profile.Plan.Arguments, "acceptEdits") || slices.Contains(profile.Plan.Arguments, "bypassPermissions") {
		t.Fatalf("historical workspace-write argv changed: %q", profile.Plan.Arguments)
	}
}
