package recheckcommand_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/catalogref"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// isCurrentRecheckTarget reports whether reference is one of the eight exact
// revisions that recover earlier ones: Claude print native-permissions-v7 (read-only) and -v8
// (write), the retained interactive-v8, and the unchanged CCR v7 and v7-modeled.
func isCurrentRecheckTarget(reference predicateref.PredicateRef) bool {
	switch reference.Version + "@" + reference.SHA256 {
	case "native-permissions-v7@2530e7b7bcf98a8220c6b7e638ccd56f2630ff9c28f815f0c7442b6269ba9b56",
		"native-permissions-v8@a7491fea08920b25ac7545225aaf9762a69e5198c3aca2179fff901817e97472",
		"interactive-v8@01cf5f4ac1c18ed58d505d6e28c190c2b67710a3e03253bb131f2467fc571a41",
		"interactive-v8@c1bdfb35404669479813bfc43e42788e7d1c0e66b11a3502aab4aa02b6f01e5c",
		"ccr-foreground-v7@7447125836ee96e2d8d16760d4dcb90c78d619bf75ef50f6343a012ffaf213cb",
		"ccr-foreground-v7@568f56184cec02f9a853099eaf2a4b3b827baec1df97af735013d02b53ae6a6d",
		"ccr-foreground-v7-modeled@92e13e9d0405eb9b097a78289d9e5e3b017c62f54e48dec8cb1627840732c647",
		"ccr-foreground-v7-modeled@e61c42768544e0e79fa71a31cf5594ae31d2ad4115aa18b33c7584956b32f32d":
		return true
	default:
		return false
	}
}

// retainedAdvisorySources are the eight frozen principal-only advisory
// revisions that were current before follow-up projection: print
// native-permissions-v5 (read-only) and -v6 (write), interactive-v6, and CCR v6
// and v6-modeled, each identified by its exact digest.
func retainedAdvisorySources(t *testing.T) []recheckrecords.Source {
	t.Helper()
	claudeRegistration, ccrRegistration := claude.Registration(), ccr.Registration()
	var sources []recheckrecords.Source
	for _, spec := range []struct {
		registration          commonprovider.Registration
		mode, version, digest string
	}{
		{claudeRegistration, config.ModeReadOnly, "native-permissions-v5", "a4f38219dcb1a105cf20c75f54341effde2310b6a15f61665a3b597eaa205fa8"},
		{claudeRegistration, config.ModeWorkspaceWrite, "native-permissions-v6", "7b64659e74a5b11e4717b5f942efa577544c2dd0730479e0f47a05ff0402bd8b"},
		{claudeRegistration, config.ModeReadOnly, "interactive-v6", "f06decd5719453bb8282dcb464befef53e0511e63b05ca71cf78b32bc622876c"},
		{claudeRegistration, config.ModeWorkspaceWrite, "interactive-v6", "2e7aeed42a66ad48127010a0591187a83a39c58a02973b1037542052020b2b95"},
		{ccrRegistration, config.ModeReadOnly, "ccr-foreground-v6", "7076f23f03b4560307f3543c47aa7afe25f6e7f716df9db84f2b66820eb27cdf"},
		{ccrRegistration, config.ModeWorkspaceWrite, "ccr-foreground-v6", "fb854fcff38fd76896c85710067517612a1cda601957818fe602b861f36615fd"},
		{ccrRegistration, config.ModeReadOnly, "ccr-foreground-v6-modeled", "fcc68c97680afa51aabe05f85319c27352bb267d5063cc560bcc970e2995dcaa"},
		{ccrRegistration, config.ModeWorkspaceWrite, "ccr-foreground-v6-modeled", "b66e115dbcaa16aa8d46fdaf6fd64b4489c287b7bc380b65c6d4f7bfd004692e"},
	} {
		sources = append(sources, recheckrecords.Source{
			Provider: spec.registration.Description.ID, Interactive: strings.HasPrefix(spec.version, "interactive-"),
			Reference: catalogref.Require(t, spec.registration, spec.mode, spec.version, spec.digest),
		})
	}
	return sources
}

// TestHistoricalClaudeStreamRechecksRecoverCurrentAnswerThroughProductionStores
// seals each eligible source in a production task store, publishes its
// original rejection, then runs the public recheck command twice. The derived
// answer is the current target's: every accepted root answer, framed.
func TestHistoricalClaudeStreamRechecksRecoverCurrentAnswerThroughProductionStores(t *testing.T) {
	t.Parallel()
	registry := nativecatalog.New().Registry()
	sources := providerRecheckSources(t, registry)
	for _, source := range sources {
		t.Run(source.Provider+"/"+source.Reference.Mode+"/"+source.Reference.Version, func(t *testing.T) {
			root, taskID := recheckrecords.Rejected(t, registry, source)
			// Answer bodies never carry the session, so a fixed one suffices.
			want := recheckrecords.Expected(t, recheckrecords.Stdout(source, "00000000-0000-0000-0000-000000000000"))
			first := runRecheckTestCommand(t, registry, root, taskID, "recheck", 0)
			assertRecoveredResponse(t, first, source.Target, want)
			cached := runRecheckTestCommand(t, registry, root, taskID, "recheck", 0)
			if cached.Recheck == nil || cached.Recheck.AssessmentID != first.Recheck.AssessmentID || cached.Recheck.Target != source.Target {
				t.Fatalf("cached recheck changed: first=%+v cached=%+v", first.Recheck, cached.Recheck)
			}
			assertRecoveredResponse(t, cached, source.Target, want)
			if collect := runRecheckTestCommand(t, registry, root, taskID, "collect", 4); collect.Publication != task.PublicationRejected.String() {
				t.Fatalf("original rejection changed: %+v", collect)
			}
		})
	}
}

func providerRecheckSources(t *testing.T, registry predicate.Registry) []recheckrecords.Source {
	t.Helper()
	var sources []recheckrecords.Source
	versions := map[string][]string{}
	for _, registration := range []commonprovider.Registration{claude.Registration(), ccr.Registration()} {
		for _, interpreter := range registration.Interpreters {
			reference := interpreter.Reference()
			recovery, err := registry.ResolveRecovery(reference)
			if err != nil {
				continue
			}
			interactive := strings.HasPrefix(reference.Version, "interactive-")
			sources = append(sources, recheckrecords.Source{
				Provider: registration.Description.ID, Interactive: interactive, OpaqueContent: recheckrecords.Scoped(reference),
				Reference: reference, Target: recovery.Target(),
			})
			key := registration.Description.ID + "/" + reference.Mode
			versions[key] = append(versions[key], reference.Version)
		}
	}
	want := map[string][]string{
		"claude:print/read-only":       {"interactive-v1", "interactive-v2", "interactive-v3", "interactive-v4", "interactive-v5", "native-permissions-v1", "native-permissions-v2", "native-permissions-v3", "native-permissions-v4"},
		"claude:print/workspace-write": {"interactive-v1", "interactive-v2", "interactive-v3", "interactive-v4", "interactive-v5", "native-permissions-v2", "native-permissions-v3", "native-permissions-v4", "native-permissions-v5"},
		"ccr:print/read-only":          {"ccr-foreground-v1", "ccr-foreground-v2", "ccr-foreground-v3", "ccr-foreground-v3-modeled", "ccr-foreground-v4", "ccr-foreground-v4-modeled", "ccr-foreground-v5", "ccr-foreground-v5-modeled"},
		"ccr:print/workspace-write":    {"ccr-foreground-v1", "ccr-foreground-v2", "ccr-foreground-v3", "ccr-foreground-v3-modeled", "ccr-foreground-v4", "ccr-foreground-v4-modeled", "ccr-foreground-v5", "ccr-foreground-v5-modeled"},
	}
	for key, wanted := range want {
		got := slices.Sorted(slices.Values(versions[key]))
		if !slices.Equal(got, wanted) {
			t.Fatalf("%s eligible recovery sources=%q want=%q", key, got, wanted)
		}
	}
	scoped := 0
	for _, source := range sources {
		if !isCurrentRecheckTarget(source.Target) || source.Target.Adapter != source.Reference.Adapter || source.Target.Mode != source.Reference.Mode {
			t.Fatalf("%s recovers to a non-current target %+v", source.Reference.Version, source.Target)
		}
		if source.OpaqueContent {
			scoped++
		}
	}
	if scoped != 8 {
		t.Fatalf("%d eligible sources are frozen scoped revisions, want all 8", scoped)
	}
	return sources
}

func TestProviderRecheckFixtureKeepsSealedEvidenceImmutable(t *testing.T) {
	registry := nativecatalog.New().Registry()
	sources := providerRecheckSources(t, registry)
	root, taskID := recheckrecords.Rejected(t, registry, sources[0])
	stdoutPath := filepath.Join(root, "tasks", taskID, "raw", "stdout")
	before, err := os.ReadFile(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	runRecheckTestCommand(t, registry, root, taskID, "recheck", 0)
	after, err := os.ReadFile(stdoutPath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("recheck changed sealed stdout: %v", err)
	}
}

// TestScopedRecheckSourcesRejectOnlyOpaqueContent keeps the frozen scoped
// semantics visible: each scoped source publishes the principal answer from
// the neutral follow-up cycle, so its recheck rejection above comes only from
// the unknown content block the current follow-up revision accepts.
func TestScopedRecheckSourcesRejectOnlyOpaqueContent(t *testing.T) {
	registry := nativecatalog.New().Registry()
	for _, source := range providerRecheckSources(t, registry) {
		if !source.OpaqueContent {
			continue
		}
		t.Run(source.Provider+"/"+source.Reference.Mode+"/"+source.Reference.Version, func(t *testing.T) {
			source.OpaqueContent = false
			root, taskID, outcome := recheckrecords.Seal(t, registry, source)
			if outcome.Verdict != task.VerdictCommitted {
				t.Fatalf("scoped source %+v on the neutral cycle: verdict=%q diagnostics=%+v, want committed", source.Reference, outcome.Verdict, outcome.Diagnostics)
			}
			answer, err := os.ReadFile(filepath.Join(root, "tasks", taskID, outcome.Payload.Basename))
			if err != nil || string(answer) != recheckrecords.Answer {
				t.Fatalf("scoped source answer=%q err=%v, want %q", answer, err, recheckrecords.Answer)
			}
		})
	}
}

// TestRetainedAdvisoryRejectionsDoNotAdvertiseRecheck keeps collect's guidance
// for the frozen advisory revisions. The current follow-up revisions share
// their verdict rules and differ only in answer projection, the failed-request
// class, and the quota diagnostic, so no rejected advisory evidence is
// recoverable: such a source must not resolve a recovery target, and collect
// must keep stop_and_report instead of offering a recheck that re-rejects.
func TestRetainedAdvisoryRejectionsDoNotAdvertiseRecheck(t *testing.T) {
	registry := nativecatalog.New().Registry()
	for _, source := range retainedAdvisorySources(t) {
		t.Run(source.Provider+"/"+source.Reference.Mode+"/"+source.Reference.Version, func(t *testing.T) {
			if recovery, err := registry.ResolveRecovery(source.Reference); err == nil {
				t.Errorf("frozen advisory source offers recovery target %+v", recovery.Target())
			}
			source.RefusedPrincipal = true
			root, taskID := recheckrecords.Rejected(t, registry, source)
			collect := runRecheckTestCommand(t, registry, root, taskID, "collect", 4)
			if collect.Failure == nil || collect.Failure.NextAction != "stop_and_report" {
				t.Fatalf("rejected advisory task advertises %+v, want stop_and_report", collect.Failure)
			}
		})
	}
}
