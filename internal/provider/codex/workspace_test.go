package codex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestNativeNonGitLaunchPreservesRecordedContracts(t *testing.T) {
	for _, mode := range []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode} {
		for _, historical := range []bool{false, true} {
			for _, resume := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/historical=%t/resume=%t", mode, historical, resume), func(t *testing.T) {
					testRecordedNativeLaunch(t, mode, historical, resume)
				})
			}
		}
	}
}

func testRecordedNativeLaunch(t *testing.T, mode string, historical, resume bool) {
	t.Helper()
	request, _ := cxprofile.Reconstruction(t)
	request.Mode, request.RequestedConfig.Permission = mode, mode
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "custom-model", "high"
	if err := os.RemoveAll(filepath.Join(request.CanonicalCwd, ".git")); err != nil {
		t.Fatal(err)
	}
	ref := cxcontract.ReferenceForMode(mode)
	if historical {
		ref = cxcontract.HistoricalV3ReferenceForMode(mode)
	}
	meta := taskmeta.MetaRecord{
		Predicate: ref, RuntimePreflightSHA256: cxfixture.SpecHash,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Policy: &effectivepolicy.PolicyDetails{ProfileRevision: providernative.NativeProfileRevision}},
	}
	request.PriorSession = nil
	if resume {
		request.PriorSession = &taskspec.PriorSession{Provider: cxcontract.Provider, ConversationID: cxfixture.ThreadID, PredecessorTaskID: cxfixture.TaskID}
	}
	candidate, err := PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Admit()
	if err != nil {
		t.Fatal(err)
	}
	args := profile.Plan.Arguments
	if slices.Contains(args, "--skip-git-repo-check") == historical ||
		slices.Contains(candidate.Inspection.Runtime.RequiredFlags, "--skip-git-repo-check") == historical ||
		!profile.Plan.Predicate.Equal(ref) || profile.Plan.OutputArtifacts[0].ArgumentIndex != 15 ||
		!slices.Contains(args, `model_reasoning_effort="high"`) || !slices.Contains(args, "custom-model") ||
		slices.Contains(args, "resume") != resume {
		t.Fatalf("historical=%t resume=%t profile=%+v requirements=%+v", historical, resume, profile, candidate.Inspection.Runtime)
	}
	if historical {
		assertHistoricalNativeArguments(t, request, args, resume)
	}
}

func assertHistoricalNativeArguments(t *testing.T, request taskspec.TaskRecord, args []string, resume bool) {
	t.Helper()
	want := []string{
		"exec", "--json", "--color", "never", "--sandbox", request.Mode, "-c", `approval_policy="never"`,
		"--model", "custom-model", "-c", `model_reasoning_effort="high"`, "--cd", request.CanonicalCwd, "--output-last-message", "",
	}
	if resume {
		want = append(want, "resume", cxfixture.ThreadID)
	}
	want = append(want, "-")
	if !slices.Equal(args, want) {
		t.Fatalf("historical launch changed: got=%q want=%q", args, want)
	}
}

func TestCodexRecoveryHasOneProductionTarget(t *testing.T) {
	catalog, err := commonprovider.NewCatalog(Registration(), ReviewRegistration())
	if err != nil {
		t.Fatal(err)
	}
	registry := catalog.Registry()
	for _, mode := range []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode} {
		sources := []predicateref.PredicateRef{cxcontract.HistoricalCurrentRuntimeReferenceForMode(mode), cxcontract.HistoricalRuntimeReferenceForMode(mode)}
		if mode == cxcontract.Mode {
			sources = append(sources, cxcontract.LegacyReference())
		}
		for _, source := range sources {
			recovery, err := registry.ResolveRecovery(source)
			if err != nil || !recovery.Target().Equal(cxcontract.HistoricalV3ReferenceForMode(mode)) {
				t.Fatalf("source=%+v recovery=%v err=%v", source, recovery, err)
			}
		}
		for _, source := range []predicateref.PredicateRef{cxcontract.HistoricalV3ReferenceForMode(mode), cxcontract.HistoricalV4ReferenceForMode(mode), cxcontract.ReferenceForMode(mode)} {
			if _, err := registry.Resolve(source); err != nil {
				t.Fatal(err)
			}
			if _, err := registry.ResolveRecovery(source); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
				t.Fatalf("unexpected recovery for %+v: %v", source, err)
			}
		}
	}
}
