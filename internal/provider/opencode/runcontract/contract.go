package runcontract

import (
	"strings"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	// v2, v3, and v4 remain registered for sealed evidence produced by earlier
	// interpreters. Run-dialect records use v5, whose parser additionally
	// tolerates an empty repeated step marker. Fresh tasks use the ACP
	// predicate instead.
	Version                             = "5"
	historicalCurrentV4PredicateVersion = "4"
	historicalCurrentPredicateVersion   = "3"
	historicalPredicateVersion          = "2"
	legacyPredicateVersion              = "1"
)

// contractReadOnly and contractWorkspaceWrite are immutable descriptions of
// the JSONL result contract.  They describe adapter behavior, not an
// OpenCode release and therefore remain valid as the CLI evolves.
const contractReadOnly = `{"adapter":"opencode:run","mode":"read-only","version":"1","native":"OpenCode run JSONL producer","permissions":"read-only selects the adapter-owned delegation-layer-read-only agent, runs in pure mode, disables project configuration and automatic compaction, passes inline OPENCODE_CONFIG_CONTENT with explicit deny rules at both global and agent scope for mutation, shell, subagent, network, and unknown tools while allowing read, grep, glob, and list, and verifies the effective debug configuration before admission and launch","events":{"line":"one UTF-8 JSON object per line, at most 1048576 bytes; final line may omit newline","identity":"every event has one exact sessionID in the ses_ form; exactly one session is accepted and fresh or resumed identity is checked","steps":"step_start opens one step; step_finish closes it; reason=tool-calls permits another step and reason=stop is the sole terminal result","text":"text part.text strings are accumulated only inside an active step; reasoning and completed tool events are structurally checked but are not answers","tool":"tool_use state completed or error is structurally checked; an error may be followed by a successful retry","error":"error events are provider failures","unknown":"unknown event types and malformed or conflicting event shapes reject","bounds":"captured event lines, retained answer text, and at most 1024 usage rows are bounded"},"success":"exit_code=0, sealed error empty, one matching session identity, at least one step_start, a terminal step_finish with reason stop, and non-whitespace text","failure":"malformed or oversized JSONL, invalid UTF-8, missing or conflicting identity, missing terminal step_finish, empty answer, provider error, nonzero exit, start failure, seal error, read-only policy drift, or usage row bound exceeded rejects","usage":"each completed step's provider-event accounting is exposed with unknown scope; no conversation total is synthesized"}` + "\n"

const contractWorkspaceWrite = `{"adapter":"opencode:run","mode":"workspace-write","version":"1","native":"OpenCode run JSONL producer","permissions":"workspace-write uses an adapter-owned agent with explicit read, search, and edit allows plus deny rules for shell, subagents, network, and unknown tools, keeps external_directory:deny for path-based tools, disables project configuration and automatic compaction, runs in pure mode, and passes the caller-selected native --auto approval; workspace-write requires the selected workspace to be the Git checkout root because native patch moves can widen destinations within a checkout","events":{"line":"one UTF-8 JSON object per line, at most 1048576 bytes; final line may omit newline","identity":"every event has one exact sessionID in the ses_ form; exactly one session is accepted and fresh or resumed identity is checked","steps":"step_start opens one step; step_finish closes it; reason=tool-calls permits another step and reason=stop is the sole terminal result","text":"text part.text strings are accumulated only inside an active step; reasoning and completed tool events are structurally checked but are not answers","error":"error events are provider failures","unknown":"unknown event types and malformed or conflicting event shapes reject","bounds":"captured event lines, retained answer text, and at most 1024 usage rows are bounded"},"success":"exit_code=0, sealed error empty, one matching session identity, at least one step_start, a terminal step_finish with reason stop, and non-whitespace text","failure":"malformed or oversized JSONL, invalid UTF-8, missing or conflicting identity, missing terminal step_finish, empty answer, provider error, nonzero exit, start failure, seal error, workspace policy drift, or usage row bound exceeded rejects","usage":"each completed step's part.tokens and part.cost are copied as an independent provider-event record with unknown scope; no conversation total is synthesized"}` + "\n"

const nativeContractReadOnly = `{"adapter":"opencode:run","mode":"read-only","version":"2","native":"OpenCode run JSONL producer","permissions":"read-only selects the native plan agent; OpenCode owns configuration, MCP servers, hooks, plugins, skills, authentication, and permissions; the adapter supplies no inline policy or pure-mode override","events":"the current interpreter preserves the legacy JSONL identity, step lifecycle, text selection, tool-state, malformed-event, and bounded-output rules","success":"exit_code=0, sealed error empty, one matching session identity, at least one step_start, a terminal step_finish with reason stop, and non-whitespace text","failure":"malformed or oversized JSONL, invalid UTF-8, missing or conflicting identity, missing terminal step_finish, empty answer, provider error, nonzero exit, start failure, seal error, or usage row bound exceeded rejects","usage":"each completed step's provider-event accounting is exposed with unknown scope; no conversation total is synthesized"}` + "\n"

const nativeContractWorkspaceWrite = `{"adapter":"opencode:run","mode":"workspace-write","version":"2","native":"OpenCode run JSONL producer","permissions":"workspace-write selects the native build agent and passes native --auto approval; OpenCode owns configuration, MCP servers, hooks, plugins, skills, authentication, permissions, and Git settings; the adapter does not impose an independent workspace boundary","events":"the current interpreter preserves the legacy JSONL identity, step lifecycle, text selection, tool-state, malformed-event, and bounded-output rules","success":"exit_code=0, sealed error empty, one matching session identity, at least one step_start, a terminal step_finish with reason stop, and non-whitespace text","failure":"malformed or oversized JSONL, invalid UTF-8, missing or conflicting identity, missing terminal step_finish, empty answer, provider error, nonzero exit, start failure, seal error, or usage row bound exceeded rejects","usage":"each completed step's part.tokens and part.cost are copied as an independent provider-event record with unknown scope; no conversation total is synthesized"}` + "\n"

func ContractForMode(mode string) string {
	return currentContractForMode(mode, Version, "the current interpreter validates bounded JSONL identity and event shapes; an empty repeated step_start before meaningful step content is ignored, each step_start opens a step, each step_finish closes it, reason=tool-calls permits another step, and reason=stop selects that step as the current final answer until a later step supersedes it")
}

func currentContractForMode(mode, version, stepDescription string) string {
	contract := nativeContractWorkspaceWrite
	if mode == opconfig.ModeReadOnly {
		contract = nativeContractReadOnly
	} else if mode != opconfig.ModeWorkspaceWrite {
		return ""
	}
	contract = strings.Replace(contract, `"version":"2"`, `"version":"`+version+`"`, 1)
	contract = strings.Replace(contract, "the current interpreter preserves the legacy JSONL identity, step lifecycle, text selection, tool-state, malformed-event, and bounded-output rules", stepDescription, 1)
	contract = strings.Replace(contract, "malformed or oversized JSONL", "malformed JSONL or invalid relevant control values", 1)
	contract = strings.Replace(contract, "or usage row bound exceeded", "; malformed optional usage is ignored", 1)
	return contract
}

func historicalCurrentV4ContractForMode(mode string) string {
	return currentContractForMode(mode, historicalCurrentV4PredicateVersion, "the current interpreter validates bounded JSONL identity and event shapes; each step_start opens a step, each step_finish closes it, reason=tool-calls permits another step, and reason=stop selects that step as the current final answer until a later step supersedes it")
}

func historicalCurrentContractForMode(mode string) string {
	contract := nativeContractWorkspaceWrite
	if mode == opconfig.ModeReadOnly {
		contract = nativeContractReadOnly
	} else if mode != opconfig.ModeWorkspaceWrite {
		return ""
	}
	contract = strings.Replace(contract, `"version":"2"`, `"version":"3"`, 1)
	contract = strings.Replace(contract, "and bounded-output rules", "and offset-streamed answer rules", 1)
	contract = strings.Replace(contract, "malformed or oversized JSONL", "malformed JSONL or invalid relevant control values", 1)
	contract = strings.Replace(contract, "or usage row bound exceeded", "; malformed optional usage is ignored", 1)
	return contract
}

func legacyContractForMode(mode string) string {
	if mode == opconfig.ModeReadOnly {
		return contractReadOnly
	}
	if mode == opconfig.ModeWorkspaceWrite {
		return contractWorkspaceWrite
	}
	return ""
}

// ReferenceForMode returns the newest run-dialect predicate reference.
func ReferenceForMode(mode string) predicateref.PredicateRef {
	contract := ContractForMode(mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{
		Adapter: opconfig.ProviderOpenCodeRun,
		Mode:    mode,
		Version: Version,
		SHA256:  taskdigest.ComputeSHA256([]byte(contract)),
	}
}

func HistoricalReferenceForMode(mode string) predicateref.PredicateRef {
	contract := nativeContractForMode(mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: opconfig.ProviderOpenCodeRun, Mode: mode, Version: historicalPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func HistoricalCurrentReferenceForMode(mode string) predicateref.PredicateRef {
	contract := historicalCurrentContractForMode(mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: opconfig.ProviderOpenCodeRun, Mode: mode, Version: historicalCurrentPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func HistoricalCurrentV4ReferenceForMode(mode string) predicateref.PredicateRef {
	contract := historicalCurrentV4ContractForMode(mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: opconfig.ProviderOpenCodeRun, Mode: mode, Version: historicalCurrentV4PredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func nativeContractForMode(mode string) string {
	if mode == opconfig.ModeReadOnly {
		return nativeContractReadOnly
	}
	if mode == opconfig.ModeWorkspaceWrite {
		return nativeContractWorkspaceWrite
	}
	return ""
}

// LegacyReference returns the historical workspace-write predicate reference
// for callers that use the provider's default mode.
func LegacyReference() predicateref.PredicateRef {
	return LegacyReferenceForMode(opconfig.ModeWorkspaceWrite)
}

// LegacyReferenceForMode returns the exact predicate reference used by the
// historical isolated OpenCode profile.
func LegacyReferenceForMode(mode string) predicateref.PredicateRef {
	contract := legacyContractForMode(mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{
		Adapter: opconfig.ProviderOpenCodeRun,
		Mode:    mode,
		Version: legacyPredicateVersion,
		SHA256:  taskdigest.ComputeSHA256([]byte(contract)),
	}
}
