package selection

import (
	"fmt"
	"slices"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Options struct {
	PermissionMode     string
	PredicateReference predicateref.PredicateRef
}

func Recorded(request taskspec.TaskRecord, meta taskmeta.MetaRecord) (Options, error) {
	approval := meta.EffectiveConfig.Approval
	if approval == "" {
		approval = meta.Approval
	}
	if approval == "" && !meta.Predicate.Equal(predicateref.PredicateRef{}) {
		approval = PermissionForReference(request.Mode, meta.Predicate)
		if approval == "" {
			return Options{}, fmt.Errorf("%w: unknown stored Claude native predicate", clcontract.ErrUnsupportedProfile)
		}
	}
	return Options{PermissionMode: approval, PredicateReference: meta.Predicate}, nil
}

func PermissionForReference(mode string, reference predicateref.PredicateRef) string {
	if clcontract.IsUnscopedReference(mode, reference) || slices.ContainsFunc(nativeDefaultPermissionReferences(mode), reference.Equal) {
		return clargs.NativeDefaultPermission(mode)
	}
	if reference.Equal(clcontract.LegacyNativeReferenceForMode(mode)) {
		return clargs.NativeHistoricalPermission(mode)
	}
	return ""
}

// nativeDefaultPermissionReferences lists the exact print and interactive
// references of mode admitted with its default native permission; the
// retained unscoped revisions are matched by isUnscopedReference.
func nativeDefaultPermissionReferences(mode string) []predicateref.PredicateRef {
	return []predicateref.PredicateRef{
		clcontract.ReferenceForMode(mode), clcontract.FollowUpReference(mode), clcontract.ProjectionReference(mode), clcontract.AdvisoryReference(mode), clcontract.ScopedReference(mode), clcontract.PreAttributionReferenceForMode(mode),
		clcontract.PreviousNativeProbeReferenceForMode(mode), clcontract.HistoricalNativeReferenceForMode(mode),
		clcontract.InteractionReference(mode), clcontract.FollowUpInteractionReference(mode), clcontract.AdvisoryInteractionReference(mode), clcontract.ScopedInteractionReference(mode), clcontract.UnscopedInteractionReference(mode),
		clcontract.PreAttributionInteractionReference(mode), clcontract.PreviousInteractionReference(mode), clcontract.HistoricalInteractionReference(mode),
	}
}

func Normalize(request taskspec.TaskRecord, options Options) (Options, error) {
	if options.PermissionMode == "" {
		options.PermissionMode = clargs.NativeDefaultPermission(request.Mode)
	}
	if !clargs.NativePermissionAllowed(request.Mode, options.PermissionMode) {
		return Options{}, fmt.Errorf("%w: unsupported stored Claude native permission mode %q", clcontract.ErrUnsupportedProfile, options.PermissionMode)
	}
	expected, retained := nativeReferencesForRequest(request, options.PermissionMode)
	if options.PredicateReference.Equal(predicateref.PredicateRef{}) {
		options.PredicateReference = expected
	} else if !options.PredicateReference.Equal(expected) && !slices.ContainsFunc(retained, options.PredicateReference.Equal) {
		return Options{}, fmt.Errorf("%w: stored Claude native predicate does not match permission mode", clcontract.ErrUnsupportedProfile)
	}
	return options, nil
}

// nativeReferencesForRequest returns the fresh reference for a native request
// and the retained references a stored task of the same shape may carry.
func nativeReferencesForRequest(request taskspec.TaskRecord, permissionMode string) (predicateref.PredicateRef, []predicateref.PredicateRef) {
	mode := request.Mode
	if request.RequestedConfig.Interactive {
		return clcontract.InteractionReference(mode), []predicateref.PredicateRef{
			clcontract.FollowUpInteractionReference(mode), clcontract.HistoricalInteractionReference(mode), clcontract.PreviousInteractionReference(mode), clcontract.PreAttributionInteractionReference(mode),
			clcontract.UnscopedInteractionReference(mode), clcontract.ScopedInteractionReference(mode), clcontract.AdvisoryInteractionReference(mode),
		}
	}
	if permissionMode == clargs.NativeHistoricalPermission(mode) {
		return clcontract.LegacyNativeReferenceForMode(mode), nil
	}
	return clcontract.ReferenceForMode(mode), []predicateref.PredicateRef{
		clcontract.FollowUpReference(mode), clcontract.HistoricalNativeReferenceForMode(mode), clcontract.PreviousNativeProbeReferenceForMode(mode), clcontract.PreAttributionReferenceForMode(mode),
		clcontract.UnscopedReference(mode), clcontract.ScopedReference(mode), clcontract.AdvisoryReference(mode), clcontract.ProjectionReference(mode),
	}
}
