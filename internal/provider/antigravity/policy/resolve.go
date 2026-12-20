package policy

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/environment"
	agyinventory "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/inventory"
	agyruntime "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/runtime"
	agysettings "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/settings"
	agytrust "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/trust"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func Resolve(identity agyruntime.Identity, environment agyenv.Profile, inventory agyinventory.PolicyInventory) (effectivepolicy.EffectiveConfig, error) {
	if !inventory.Project.BaselineCandidate {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: only the sparse default CLI project is supported", agycontract.ErrUnsupportedProfile)
	}
	settings, err := validatePolicySources(inventory)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	if err = agytrust.Validate(settings.TrustedWorkspaces, inventory.Workspace); err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	settings = agysettings.Normalize(settings)
	details := &effectivepolicy.PolicyDetails{ProfileRevision: agycontract.ProfileRevision, RuntimeSHA256: identity.SHA256, Workspace: inventory.Workspace, WritableRoots: slices.Clone(environment.WritableRoots)}
	for _, source := range inventory.Sources {
		details.Sources = append(details.Sources, effectivepolicy.PolicySourceDigest{Path: source.Path, Kind: "file:" + string(source.Kind), Present: source.Present, SHA256: source.SHA256})
	}
	for _, directory := range inventory.Directories {
		details.Sources = append(details.Sources, effectivepolicy.PolicySourceDigest{Path: directory.Path, Kind: "directory:" + string(directory.Kind), Present: directory.Present, SHA256: directory.SHA256})
	}
	slices.SortFunc(details.Sources, func(a, b effectivepolicy.PolicySourceDigest) int {
		if order := cmp.Compare(a.Path, b.Path); order != 0 {
			return order
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	effective := effectivepolicy.EffectiveConfig{Containment: agycontract.Mode, Approval: "accept-edits:" + string(settings.ToolPermission) + ":headless-deny", Policy: details}
	encoded, err := controlrecord.MarshalCanonical(effective)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	effective.Digest = taskdigest.ComputeSHA256(encoded)
	if err = effectivepolicy.ValidateEffectiveConfig(effective); err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	return effective, nil
}
