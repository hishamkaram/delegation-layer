// Package contributorprovider is a finite provider and protocol fixture used
// by the contributor-proof acceptance exercise. It is deliberately not
// registered in the production catalog.
package contributorprovider

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/contributorprovider/protocol"
)

const (
	// Provider is a structurally valid test-only provider ID. It must never be
	// added to app.NativeCatalog.
	Provider        = "synthetic:contributor-proof"
	Mode            = "read-only"
	Version         = "2"
	frozenVersion   = "1"
	ProfileRevision = "contributor-proof-v1"
	Protocol        = protocol.Protocol

	RuntimeInputName = protocol.RuntimeInputName
	ToolsInputName   = protocol.ToolsInputName
	OutputName       = protocol.OutputName

	CasePresent      = protocol.CasePresent
	CaseAbsent       = protocol.CaseAbsent
	CaseEmpty        = protocol.CaseEmpty
	CaseConflict     = protocol.CaseConflict
	CaseRejected     = protocol.CaseRejected
	CaseMalformed    = protocol.CaseMalformed
	CaseWrongTask    = protocol.CaseWrongTask
	CaseWrongSession = protocol.CaseWrongSession
	CaseResume       = protocol.CaseResume
	CaseNonzero      = protocol.CaseNonzero
)

// MaxEnvelopeBytes bounds this synthetic protocol's one-turn stdout record.
// The core still bounds and seals the complete raw evidence independently.
const MaxEnvelopeBytes = protocol.MaxEnvelopeBytes

// MaxBriefBytes bounds the finite JSON request consumed from stdin.
const MaxBriefBytes = protocol.MaxBriefBytes

// OutputWriterContract is the shared core's completion contract for the optional answer artifact.
const OutputWriterContract = launchfiles.OutputWriterProcessExitEOF

// contractV1 is immutable interpretation policy. Any semantic change needs a
// new protocol/predicate revision while this implementation remains available
// for collection of sealed v1 evidence.
const contractV1 = `{"adapter":"synthetic:contributor-proof","mode":"read-only","version":"1","protocol":"contributor-proof/v1","envelope":{"fields":"protocol,task_id,session_id,status,answer; one strict JSON object; no unknown or duplicate fields","status":"complete|rejected","answer":"UTF-8 string","max_bytes":1048576},"brief":{"fields":"case,answer?,nonce?","stdin":"one bounded strict JSON object followed by EOF","max_bytes":174677},"identity":"session_id is session-[0-9a-f]{32}; envelope task_id equals seal task_id; session_id equals expected and recorded session when supplied","success":"status=complete,exit_code=0,answer non-whitespace; absent answer.txt uses envelope answer; present answer.txt must be nonempty and byte-identical","failure":"rejected status or nonzero exit; empty or conflicting answer.txt rejects; malformed envelope and identity mismatch reject","runtime":"create-once nonsecret launch/completion receipts and private per-session remembered nonce or answer file"}` + "\n"

// contractV2 keeps every v1 rule and adds a turn with several answers.
const contractV2 = `{"adapter":"synthetic:contributor-proof","mode":"read-only","version":"2","single":"a contributor-proof/v1 envelope is interpreted exactly as version 1","several":{"protocol":"contributor-proof/v2","fields":"protocol,task_id,session_id,status,answers; one strict JSON object; no unknown or duplicate fields","status":"complete","answers":"two or more {origin,text}; origin is caller|task-notification|guidance; text is any UTF-8 string, empty included","max_bytes":1048576,"artifact":"answer.txt must be absent"},"result":"one answer is byte-exact; several start with [delegate responses v1] and a newline, then per answer in order [delegate response result_index=N origin=O bytes=K], a newline, exactly K bytes and a newline","failure":"nonzero exit; malformed envelope, identity mismatch or a present answer.txt reject"}` + "\n"

// Contract returns the canonical bytes whose digest identifies the predicate.
func Contract() string { return contractV2 }

// ContractDigest returns the lowercase SHA-256 digest bound into Reference.
func ContractDigest() string { return taskdigest.ComputeSHA256([]byte(contractV2)) }

// Reference returns the exact predicate reference of new tasks.
func Reference() predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: Provider, Mode: Mode, Version: Version, SHA256: ContractDigest()}
}

// FrozenReference identifies version 1, kept only to replay recorded tasks.
func FrozenReference() predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: Provider, Mode: Mode, Version: frozenVersion, SHA256: taskdigest.ComputeSHA256([]byte(contractV1))}
}

// Brief is the finite JSON request sent to the fixture over stdin. Answer and
// nonce are omitted on a resume case so the provider must recover the nonce
// from its private runtime session file.
type Brief = protocol.Brief

// Envelope is the complete one-turn stdout record. Strict decoding rejects
// missing, duplicate, unknown, trailing, and incorrectly typed fields.
type Envelope = protocol.Envelope

// RuntimeConfig is the non-secret provider runtime configuration materialized
// by the core. The directory must be outside the workspace and task state.
type RuntimeConfig = protocol.RuntimeConfig

// ToolsConfig is the minimal non-secret policy configuration materialized by
// the core. The fixture performs no tool operation; workspace writes are
// always forbidden.
type ToolsConfig = protocol.ToolsConfig
