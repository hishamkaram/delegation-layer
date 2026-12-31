// Package contract defines recorded Pi predicate revisions, modes and tools.
package contract

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	Provider = config.ProviderPiJSON

	ModeReadOnly       = config.ModeReadOnly
	ModeWorkspaceWrite = config.ModeWorkspaceWrite
	Mode               = ModeReadOnly

	// ProfileRevision identifies the local effective-policy shape. It is
	// adapter metadata and is never compared with a Pi version or digest.
	ProfileRevision = "pi-direct-cli-v1"

	MaxEventLineBytes = controlrecord.MaxControlRecordSize
	readBufferBytes   = 32 * 1024
	AnswerChunkBytes  = 32 * 1024

	// predicateVersion identifies the pre-v5 interpreter contract, independent
	// of the installed Pi CLI release. v5 is the historical native contract;
	// read-only v6 added the startup extension boundary and workspace-write v8
	// selected the documented built-in write tools. v9 additionally honors Pi's
	// native settlement and retry outcome fields. Fresh ordinary tasks in both
	// modes use v10, which also accepts messages that an extension adds between
	// turns. Every earlier revision stays registered for replay.
	PredicateVersion        = "4"
	CurrentPredicateVersion = "5"
	PriorReadOnlyVersion    = "6"
	PriorWorkspaceVersion   = "8"
	OutcomeEvidenceVersion  = "9"
	ExtensionMessageVersion = "10"
	CurrentReadOnlyVersion  = ExtensionMessageVersion
	CurrentWorkspaceVersion = ExtensionMessageVersion
	HistoricalPredicateV3   = "3"
	HistoricalPredicateV2   = "2"
	LegacyPredicateVersion  = "1"
	Version                 = CurrentReadOnlyVersion
)

const (
	ReadOnlyTools       = "read,grep,find,ls"
	WorkspaceWriteTools = "read,bash,edit,write"
)

// readOnlyContractV2 retains the admitted read-only v2 bytes. Historical
// interpreters use it when collecting already-admitted v2 evidence.
const readOnlyContractV2 = `{"adapter":"pi:json","mode":"read-only","version":"2","native":"Pi JSON event stream","permissions":"read-only maps the native --tools allowlist to read,grep,find,ls; provider configuration, extensions, authentication, and startup behavior remain provider-owned. Pi workspace-write is not advertised because its built-in write and edit tools accept arbitrary absolute paths without a native workspace boundary","session":"one session event with a UUID id; native session discovery and continuation use the exact recorded id","events":"one agent_start, one or more turn_start/turn_end pairs, and one agent_end in order; message events may occur between turn_start and turn_end; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, missing lifecycle completion, unsuccessful assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, or more than 1024 retained usage rows reject","tools":"read,grep,find,ls"}` + "\n"

// readOnlyContractV3 retains the exact bytes admitted before the current
// interpreter changed its retry-marker semantics.
const readOnlyContractV3 = `{"adapter":"pi:json","mode":"read-only","version":"3","native":"Pi JSON event stream","permissions":"read-only maps the native --tools allowlist to read,grep,find,ls; provider configuration, extensions, authentication, and startup behavior remain provider-owned","session":"one session event with a UUID id; native session discovery and continuation use the exact recorded id","events":"one or more sequential complete native agent cycles may occur within one CLI invocation for retries, compaction, or extension followups; each cycle has agent_start, one or more turn_start/turn_end pairs, and agent_end in order; message events may occur between turn_start and turn_end; auto_retry_start requires a subsequent complete cycle; auto_retry_end is completion telemetry and does not require another cycle; retry markers do not impose provider retry policy; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final cycle must complete successfully: its final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order; agent_settled is optional for older native releases and terminal when present","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, overlapping or incomplete cycles, an auto_retry_start without a subsequent complete cycle, unsuccessful final assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, or more than 1024 retained usage rows reject","tools":"read,grep,find,ls"}` + "\n"

// readOnlyContractV4 is the current read-only evidence policy. A single CLI
// invocation may contain several complete native agent cycles; the adapter
// validates their lifecycle without reimplementing Pi's retry policy.
const readOnlyContractV4 = `{"adapter":"pi:json","mode":"read-only","version":"4","native":"Pi JSON event stream","permissions":"read-only maps the native --tools allowlist to read,grep,find,ls; provider configuration, extensions, authentication, and startup behavior remain provider-owned","session":"one session event with a UUID id; native session discovery and continuation use the exact recorded id","events":"one or more sequential complete native agent cycles may occur within one CLI invocation for retries, compaction, or extension followups; each cycle has agent_start, one or more turn_start/turn_end pairs, and agent_end in order; auto_retry_start requires a subsequent complete cycle; auto_retry_end is accepted only within an active cycle, and a trailing marker after a successful agent_end is malformed; retry markers do not impose provider retry policy; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final cycle must complete successfully: its final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order; agent_settled is optional for older native releases and terminal when present","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, overlapping or incomplete cycles, an auto_retry_start without a subsequent complete cycle, unsuccessful final assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, or more than 1024 retained usage rows reject","tools":"read,grep,find,ls"}` + "\n"

// The v3 and v4 workspace-write contracts retain the immutable evidence
// policy admitted before the adapter selected Pi's built-in write tools.
const workspaceWriteContractV3 = `{"adapter":"pi:json","mode":"workspace-write","version":"3","native":"Pi JSON event stream","permissions":"workspace-write uses Pi's provider-native configured tools, extensions, authentication, and permission behavior; the adapter omits --tools and does not impose an independent workspace boundary","session":"one session event with a UUID id; native session discovery and continuation use the exact recorded id","events":"one or more sequential complete native agent cycles may occur within one CLI invocation for retries, compaction, or extension followups; each cycle has agent_start, one or more turn_start/turn_end pairs, and agent_end in order; auto_retry_start requires a subsequent complete cycle; auto_retry_end is completion telemetry and does not require another cycle; retry markers do not impose provider retry policy; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final cycle must complete successfully: its final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order; agent_settled is optional for older native releases and terminal when present","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, overlapping or incomplete cycles, an auto_retry_start without a subsequent complete cycle, unsuccessful final assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, or more than 1024 retained usage rows reject","tools":"provider-native configured tools"}` + "\n"

const workspaceWriteContractV4 = `{"adapter":"pi:json","mode":"workspace-write","version":"4","native":"Pi JSON event stream","permissions":"workspace-write uses Pi's provider-native configured tools, extensions, authentication, and permission behavior; the adapter omits --tools and does not impose an independent workspace boundary","session":"one session event with a UUID id; native session discovery and continuation use the exact recorded id","events":"one or more sequential complete native agent cycles may occur within one CLI invocation for retries, compaction, or extension followups; each cycle has agent_start, one or more turn_start/turn_end pairs, and agent_end in order; auto_retry_start requires a subsequent complete cycle; auto_retry_end is accepted only within an active cycle, and a trailing marker after a successful agent_end is malformed; retry markers do not impose provider retry policy; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final cycle must complete successfully: its final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order; agent_settled is optional for older native releases and terminal when present","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, overlapping or incomplete cycles, an auto_retry_start without a subsequent complete cycle, unsuccessful final assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, or more than 1024 retained usage rows reject","tools":"provider-native configured tools"}` + "\n"

// legacyContractV1 retains the exact predicate bytes used before native
// provider configuration and startup behavior became part of the provider's
// own contract.
const legacyContractV1 = `{"adapter":"pi:json","mode":"read-only","version":"1","native":"Pi JSON event stream","permissions":"--no-extensions and --offline prevent extension execution and startup package/network work; the native tool allowlist is read,grep,find,ls. Read-only admission rejects project .pi/commands migration state and a native agent directory overlapping the workspace. Pi workspace-write is not advertised because its built-in write and edit tools accept arbitrary absolute paths without a native workspace boundary","session":"one session event with a UUID id; --session-dir binds storage to the resolved native directory and continuation uses the exact recorded id","events":"one agent_start, one or more turn_start/turn_end pairs, and one agent_end in order; message events may occur between turn_start and turn_end; unknown telemetry is tolerated while unknown lifecycle events reject","result":"the final turn_end.message and final assistant message in agent_end.messages must agree; assistant stopReason=toolUse is allowed only for an intermediate tool turn and stopReason=stop is required for the final turn; text content blocks are concatenated in order","failure":"malformed or oversized JSONL, invalid UTF-8, conflicting session identity, missing lifecycle completion, unsuccessful assistant stop reasons (length, error, or aborted), provider error, nonzero exit, empty final text, startup migration that could mutate the workspace, or more than 1024 retained usage rows reject","tools":"read,grep,find,ls"}` + "\n"

func workspaceContractForVersion(version string) string {
	contract := workspaceWriteContractV4
	if version == HistoricalPredicateV3 {
		contract = workspaceWriteContractV3
	}
	if version != HistoricalPredicateV3 && version != PredicateVersion {
		return ""
	}
	return strings.Replace(contract, "agent_end in order; auto_retry_start", "agent_end in order; message events may occur between turn_start and turn_end; auto_retry_start", 1)
}

func readOnlyContractV5Historical() string {
	contract := strings.Replace(readOnlyContractV4Current(), `"version":"4"`, `"version":"5"`, 1)
	contract = strings.Replace(contract, "malformed or oversized JSONL", "malformed JSONL or invalid relevant control values", 1)
	contract = strings.Replace(contract, "or more than 1024 retained usage rows", "usage is optional and unreliable; malformed usage is ignored", 1)
	return contract
}

func readOnlyContractV6Historical() string {
	contract := strings.Replace(readOnlyContractV5Historical(), `"version":"5"`, `"version":"6"`, 1)
	return strings.Replace(contract,
		`read-only maps the native --tools allowlist to read,grep,find,ls; provider configuration, extensions, authentication, and startup behavior remain provider-owned`,
		`read-only maps the native --tools allowlist to read,grep,find,ls, disables provider extensions during startup, and pins the effective native session directory; provider configuration and authentication remain provider-owned`, 1)
}

func workspaceContractV5Historical() string {
	contract := strings.Replace(workspaceContractForVersion(PredicateVersion), `"version":"4"`, `"version":"5"`, 1)
	contract = strings.Replace(contract, "malformed or oversized JSONL", "malformed JSONL or invalid relevant control values", 1)
	contract = strings.Replace(contract, "or more than 1024 retained usage rows", "usage is optional and unreliable; malformed usage is ignored", 1)
	return contract
}

func workspaceContractV7Current() string {
	return strings.Replace(workspaceContractV5Historical(), `"version":"5"`, `"version":"7"`, 1)
}

func workspaceContractV8Historical() string {
	contract := strings.Replace(workspaceContractV7Current(), `"version":"7"`, `"version":"8"`, 1)
	contract = strings.Replace(contract,
		"workspace-write uses Pi's provider-native configured tools, extensions, authentication, and permission behavior; the adapter omits --tools and does not impose an independent workspace boundary",
		"workspace-write selects Pi's built-in read,bash,edit,write tools; provider extensions, authentication, and permission behavior remain provider-owned; the adapter does not impose an independent workspace boundary", 1)
	return strings.Replace(contract, `"tools":"provider-native configured tools"`, `"tools":"read,bash,edit,write"`, 1)
}

func readOnlyContractV4Current() string {
	return strings.Replace(readOnlyContractV4, "agent_end in order; auto_retry_start", "agent_end in order; message events may occur between turn_start and turn_end; auto_retry_start", 1)
}

// outcomeContractV9 derives the native-outcome contract from the immediately
// prior bytes of the same mode. The v9 evidence policy additionally treats an
// explicit agent_settled.aborted=true or auto_retry_end.success=false as a
// provider failure and ignores documented session display events.
func outcomeContractV9(prior, priorVersion string) string {
	contract := strings.Replace(prior, `"version":"`+priorVersion+`"`, `"version":"`+OutcomeEvidenceVersion+`"`, 1)
	contract = strings.Replace(contract,
		"unknown telemetry is tolerated while unknown lifecycle events reject",
		"auto_retry_end.success=false reports final retry failure; documented session_info_changed and thinking_level_changed display events carry no completion authority and are ignored; unknown telemetry is tolerated while unknown lifecycle events reject", 1)
	contract = strings.Replace(contract,
		"agent_settled is optional for older native releases and terminal when present",
		"agent_settled is optional for older native releases and terminal when present; agent_settled.aborted=true is a failed run", 1)
	return strings.Replace(contract,
		"provider error, nonzero exit,",
		"provider error, agent_settled.aborted=true, auto_retry_end.success=false, non-boolean or duplicate aborted or success values, nonzero exit,", 1)
}

func readOnlyContractV9Historical() string {
	return outcomeContractV9(readOnlyContractV6Historical(), PriorReadOnlyVersion)
}

func workspaceContractV9Historical() string {
	return outcomeContractV9(workspaceContractV8Historical(), PriorWorkspaceVersion)
}

// extensionMessageContractV10 derives the current contract from the v9 bytes of
// the same mode. It accepts complete extension messages outside a turn, and it
// lets a later turn of the same cycle supersede a turn cut off by the output
// limit, which Pi itself continues.
func extensionMessageContractV10(prior string) string {
	contract := strings.Replace(prior, `"version":"`+OutcomeEvidenceVersion+`"`, `"version":"`+ExtensionMessageVersion+`"`, 1)
	contract = strings.Replace(contract,
		"message events may occur between turn_start and turn_end;",
		"message events may occur between turn_start and turn_end; a message_start and its message_end with role custom are an extension message, which may also occur outside a turn, after agent_end and after agent_settled, and which is never an answer or usage; an incomplete extension message rejects;", 1)
	return strings.Replace(contract,
		"stopReason=stop is required for the final turn;",
		"stopReason=stop is required for the final turn; a turn with stopReason=length and no error does not reject when a later turn of the same cycle completes and no turn of that cycle failed for another reason;", 1)
}

func readOnlyContractV10Current() string {
	return extensionMessageContractV10(readOnlyContractV9Historical())
}

func workspaceContractV10Current() string {
	return extensionMessageContractV10(workspaceContractV9Historical())
}

// Contract returns the immutable evidence policy for mode. An empty or
// unsupported mode returns an empty string.
func Contract(mode ...string) string {
	selected := ModeReadOnly
	if len(mode) > 0 && mode[0] != "" {
		selected = mode[0]
	}
	switch selected {
	case ModeReadOnly:
		return readOnlyContractV10Current()
	case ModeWorkspaceWrite:
		return workspaceContractV10Current()
	default:
		return ""
	}
}

// ContractDigest returns the digest bound into the mode-specific predicate.
func ContractDigest(mode ...string) string {
	contract := Contract(mode...)
	if contract == "" {
		return ""
	}
	return taskdigest.ComputeSHA256([]byte(contract))
}

// ReferenceForMode returns the exact predicate reference for one Pi mode.
func ReferenceForMode(mode string) predicateref.PredicateRef {
	version := CurrentWorkspaceVersion
	if mode == ModeReadOnly {
		version = CurrentReadOnlyVersion
	}
	return ReferenceForVersion(mode, version)
}

// Reference returns the read-only predicate for compatibility with provider
// packages that expose one default reference.
func Reference() predicateref.PredicateRef { return ReferenceForMode(ModeReadOnly) }

// LegacyReference returns the historical read-only predicate reference so
// sealed evidence produced before the native-profile revision remains
// collectible.
func LegacyReference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, LegacyPredicateVersion)
}

func ReadOnlyV2Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, HistoricalPredicateV2)
}

func ReadOnlyV3Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, HistoricalPredicateV3)
}

func WorkspaceWriteV3Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, HistoricalPredicateV3)
}

func ReadOnlyV4Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, PredicateVersion)
}

func ReadOnlyV5Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, CurrentPredicateVersion)
}

func WorkspaceWriteV4Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, PredicateVersion)
}

func WorkspaceWriteV5Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, CurrentPredicateVersion)
}

func WorkspaceWriteV7Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, "7")
}

func ReadOnlyV6Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, PriorReadOnlyVersion)
}

func WorkspaceWriteV8Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, PriorWorkspaceVersion)
}

func ReadOnlyV9Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeReadOnly, OutcomeEvidenceVersion)
}

func WorkspaceWriteV9Reference() predicateref.PredicateRef {
	return ReferenceForVersion(ModeWorkspaceWrite, OutcomeEvidenceVersion)
}

func ReferenceForVersion(mode, version string) predicateref.PredicateRef {
	contract := ContractForVersion(mode, version)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func ContractForVersion(mode, version string) string {
	switch mode {
	case ModeReadOnly:
		return readOnlyContractForVersion(version)
	case ModeWorkspaceWrite:
		if version == CurrentPredicateVersion {
			return workspaceContractV5Historical()
		}
		if version == "7" {
			return workspaceContractV7Current()
		}
		if version == PriorWorkspaceVersion {
			return workspaceContractV8Historical()
		}
		if version == OutcomeEvidenceVersion {
			return workspaceContractV9Historical()
		}
		if version == CurrentWorkspaceVersion {
			return workspaceContractV10Current()
		}
		return workspaceContractForVersion(version)
	default:
		return ""
	}
}

func readOnlyContractForVersion(version string) string {
	switch version {
	case LegacyPredicateVersion:
		return legacyContractV1
	case HistoricalPredicateV2:
		return readOnlyContractV2
	case HistoricalPredicateV3:
		return readOnlyContractV3
	case PredicateVersion:
		return readOnlyContractV4Current()
	case CurrentPredicateVersion:
		return readOnlyContractV5Historical()
	case PriorReadOnlyVersion:
		return readOnlyContractV6Historical()
	case OutcomeEvidenceVersion:
		return readOnlyContractV9Historical()
	case CurrentReadOnlyVersion:
		return readOnlyContractV10Current()
	default:
		return ""
	}
}

func ValidMode(mode string) bool {
	switch mode {
	case ModeReadOnly, ModeWorkspaceWrite:
		return true
	default:
		return false
	}
}

// validSessionID accepts the UUID-shaped IDs Pi emits in its session header.
// Identity matching remains exact after this shape check.
func ValidSessionID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for index := 0; index < len(id); index++ {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if id[index] != '-' {
				return false
			}
			continue
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(id[index])) {
			return false
		}
	}
	return true
}
