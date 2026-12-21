package stream_test

import (
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	clselection "github.com/hishamkaram/delegation-layer/internal/provider/claude/selection"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestExistingPreAttributionProfileRetainsRelaxedProbeAndPredicate(t *testing.T) {
	directory := clprofilefixture.Environment(t)
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for _, interactive := range []bool{false, true} {
			request := clrequestfixture.Request()
			request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
			request.RequestedConfig.Interactive = interactive
			currentReference, frozenReference := clcontract.ReferenceForMode(mode), clcontract.PreAttributionReferenceForMode(mode)
			if interactive {
				currentReference, frozenReference = clcontract.InteractionReference(mode), clcontract.PreAttributionInteractionReference(mode)
			}
			requireFrozenReconstruction(t, request, currentReference, frozenReference, clpolicyversion.Single)
		}
	}
}

// requireFrozenReconstruction rebuilds an existing task admitted under
// frozenReference and requires its predicate, launch contract, runtime probe,
// and (for interactive tasks) live completion policy to be the frozen ones.
func requireFrozenReconstruction(t *testing.T, request taskspec.TaskRecord, currentReference, frozenReference predicateref.PredicateRef, frozenPolicy clpolicyversion.Completion) {
	t.Helper()
	fresh, err := claude.PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: fresh.Inspection.Executable, SHA256: fresh.Inspection.ExecutableSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := fresh.Finalize(facts, time.Now())
	if err != nil || !current.Plan.Predicate.Equal(currentReference) {
		t.Fatalf("fresh predicate=%+v err=%v", current.Plan.Predicate, err)
	}
	existing, err := claude.PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: frozenReference, EffectiveConfig: current.Effective, Environment: current.Plan.Environment, EnvironmentRecorded: true}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if clprofilefixture.RequireRuntimeProbeDefinition(t, existing.Inspection, []string{"--print"}) != clprofilefixture.RequireRuntimeProbeDefinition(t, fresh.Inspection, []string{"--print"}) {
		t.Fatalf("%s reconstruction changed its runtime probe", frozenReference.Version)
	}
	rebuilt, err := existing.Finalize(facts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	clprofilefixture.RequireRebuiltHistoricalProfile(t, frozenReference, current, rebuilt)
	if request.RequestedConfig.Interactive {
		stream.RequireLiveCompletionPolicy(t, current, clpolicyversion.Advisory)
		stream.RequireLiveCompletionPolicy(t, rebuilt, frozenPolicy)
	}
}

func TestExistingScopedProfilesRetainReferenceProbeAndPolicy(t *testing.T) {
	directory := clprofilefixture.Environment(t)
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		request := clrequestfixture.Request()
		request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
		requireFrozenReconstruction(t, request, clcontract.ReferenceForMode(mode), clcontract.ScopedReference(mode), clpolicyversion.Single)
		interactive := request
		interactive.RequestedConfig.Interactive = true
		requireFrozenReconstruction(t, interactive, clcontract.InteractionReference(mode), clcontract.ScopedInteractionReference(mode), clpolicyversion.Scoped)
		for _, reference := range []predicateref.PredicateRef{clcontract.ScopedReference(mode), clcontract.ScopedInteractionReference(mode)} {
			if permission := clselection.PermissionForReference(mode, reference); permission != clargs.NativeDefaultPermission(mode) {
				t.Fatalf("%s %s permission=%q", mode, reference.Version, permission)
			}
			if flags := clruntime.ForPredicate(request, reference).RequiredFlags; !reflect.DeepEqual(flags, clruntime.RuntimeRequirements().RequiredFlags) {
				t.Fatalf("%s %s runtime flags=%v", mode, reference.Version, flags)
			}
		}
		crossed := request
		crossed.Mode, crossed.RequestedConfig.Permission = clrevisionfixture.OtherMode(mode), clrevisionfixture.OtherMode(mode)
		if _, err := clselection.Normalize(crossed, clselection.Options{PredicateReference: clcontract.ScopedReference(mode)}); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatalf("%s request accepted the %s scoped revision: %v", crossed.Mode, mode, err)
		}
	}
}

func TestExistingUnscopedProfilesRetainReferenceProbeAndPolicy(t *testing.T) {
	directory := clprofilefixture.Environment(t)
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		request := clrequestfixture.Request()
		request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
		alias := clcontract.UnscopedReference(mode)
		requireFrozenReconstruction(t, request, clcontract.ReferenceForMode(mode), alias, clpolicyversion.Single)
		if permission := clselection.PermissionForReference(mode, alias); permission != clargs.NativeDefaultPermission(mode) {
			t.Fatalf("%s retained alias permission=%q", mode, permission)
		}
		if flags := clruntime.ForPredicate(request, alias).RequiredFlags; !reflect.DeepEqual(flags, clruntime.RuntimeRequirements().RequiredFlags) {
			t.Fatalf("%s retained alias runtime flags=%v", mode, flags)
		}
		// Each alias is bound to its own mode: no request of the other mode may
		// reconstruct from it.
		crossed := request
		crossed.Mode, crossed.RequestedConfig.Permission = clrevisionfixture.OtherMode(mode), clrevisionfixture.OtherMode(mode)
		if _, err := clselection.Normalize(crossed, clselection.Options{PredicateReference: alias}); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatalf("%s request accepted the %s alias: %v", crossed.Mode, mode, err)
		}
		interactive := request
		interactive.RequestedConfig.Interactive = true
		requireFrozenReconstruction(t, interactive, clcontract.InteractionReference(mode), clcontract.UnscopedInteractionReference(mode), clpolicyversion.Unscoped)
	}
}
