package launch

import (
	"fmt"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	// ACPProfileRevision persists the current ACP launch dialect in
	// Policy.ProfileRevision.
	ACPProfileRevision = "opencode-acp-v1"
	// nativeV2ProfileRevision persists the native run dialect that passed the
	// workspace as the process directory. It is reconstructed, never admitted.
	nativeV2ProfileRevision = "opencode-native-v2"
)

// Dialect identifies the OpenCode command shape a task was admitted
// with. The adapter owns it; an admitted record's profile revision selects it,
// so reconstruction never depends on the installed OpenCode release.
type Dialect int

const (
	// ACP is the current profile: `opencode acp` driven by the
	// adapter's machine protocol on the core-owned stdio transport.
	ACP Dialect = iota + 1
	// NativeV2 is the historical native run profile. The workspace is
	// the process directory and a model variant is part of the --model value.
	NativeV2
	// NativeV1 is the historical native profile, which passed the
	// workspace with --dir and the effort with --variant.
	NativeV1
	// Pure is the historical adapter-owned pure-mode profile.
	Pure
)

// ForRecord selects the launch dialect recorded by an admitted task.
// Every known profile revision maps explicitly; a record without a policy is
// the historical pure-mode profile. An unknown revision is refused rather
// than reinterpreted under another dialect.
func ForRecord(meta taskmeta.MetaRecord) (Dialect, error) {
	policy := meta.EffectiveConfig.Policy
	if policy == nil {
		return Pure, nil
	}
	switch policy.ProfileRevision {
	case ACPProfileRevision:
		return ACP, nil
	case nativeV2ProfileRevision:
		return NativeV2, nil
	case providernative.NativeProfileRevision:
		return NativeV1, nil
	case ProfileRevision:
		return Pure, nil
	default:
		return 0, fmt.Errorf("%w: unknown OpenCode profile revision", nativemode.ErrUnsupportedProfile)
	}
}

// Native reports whether OpenCode owns configuration and permissions.
func (dialect Dialect) Native() bool {
	return dialect == ACP || dialect == NativeV2 || dialect == NativeV1
}

// NativeRun reports whether the dialect is a historical native `run` launch,
// whose exact-session successors continue through ACP.
func (dialect Dialect) NativeRun() bool {
	return dialect == NativeV2 || dialect == NativeV1
}

// Requirements returns the command and flags used by the dialect's
// launch argv.
func (dialect Dialect) Requirements() (providercontract.RuntimeCapability, error) {
	switch dialect {
	case ACP:
		return RuntimeRequirements(), nil
	case NativeV2:
		return nativeV2RuntimeRequirements(), nil
	case NativeV1:
		return nativeV1RuntimeRequirements(), nil
	case Pure:
		return legacyRuntimeRequirements(), nil
	default:
		return providercontract.RuntimeCapability{}, fmt.Errorf("%w: unknown OpenCode launch dialect", nativemode.ErrUnsupportedProfile)
	}
}

// Approval names the native approval behavior recorded with the dialect.
// ACP answers native permission requests itself; the run dialects pass the
// Native --auto flag for workspace-write.
func (dialect Dialect) Approval(mode string) (string, error) {
	agent, err := nativemode.Agent(mode)
	if err != nil {
		return "", err
	}
	switch {
	case dialect == ACP && mode == ModeReadOnly:
		return agent + ":" + acpwire.RejectOnce, nil
	case dialect == ACP:
		return agent + ":" + acpwire.AllowOnce, nil
	case dialect.NativeRun() && mode == ModeWorkspaceWrite:
		return agent + ":auto", nil
	case dialect.NativeRun():
		return agent, nil
	default:
		return "", fmt.Errorf("%w: pure-mode profile has no native approval", nativemode.ErrUnsupportedProfile)
	}
}

// NativeEffectiveConfig records a native dialect under its profile revision.
// The pure-mode dialect records the adapter-owned policy instead.
func (dialect Dialect) NativeEffectiveConfig(request taskspec.TaskRecord, roots []string, runtimeSHA256, approval string) (effectivepolicy.EffectiveConfig, error) {
	switch dialect {
	case ACP:
		return providernative.NativeEffectiveConfigForRevision(request, roots, runtimeSHA256, approval, ACPProfileRevision)
	case NativeV2:
		return providernative.NativeEffectiveConfigForRevision(request, roots, runtimeSHA256, approval, nativeV2ProfileRevision)
	case NativeV1:
		return providernative.NativeEffectiveConfig(request, roots, runtimeSHA256, approval)
	case Pure:
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: pure-mode profile has no native effective configuration", nativemode.ErrUnsupportedProfile)
	default:
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: unknown OpenCode launch dialect", nativemode.ErrUnsupportedProfile)
	}
}

// RecordedPredicate returns the predicate a reconstructed record keeps. A
// Native run record keeps any registered run revision; an ACP record keeps
// exactly its recorded ACP revision of its mode, acp-v1 or acp-v2. The
// pure-mode dialect keeps its recorded predicate, or the legacy one when none
// was recorded.
func (dialect Dialect) RecordedPredicate(mode string, recorded predicateref.PredicateRef) (predicateref.PredicateRef, error) {
	switch {
	case dialect == ACP:
		if !acpprotocol.KnownReference(mode, recorded) {
			return predicateref.PredicateRef{}, fmt.Errorf("%w: OpenCode ACP record has an unknown predicate", nativemode.ErrUnsupportedProfile)
		}
		return recorded, nil
	case dialect.NativeRun():
		if isUpgradableOutputReference(mode, recorded) {
			return recorded, nil
		}
		return runcontract.ReferenceForMode(mode), nil
	case recorded != (predicateref.PredicateRef{}):
		return recorded, nil
	default:
		return runcontract.LegacyReferenceForMode(mode), nil
	}
}
