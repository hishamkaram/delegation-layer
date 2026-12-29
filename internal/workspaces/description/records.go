package description

import (
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

// Description is independent from provider outcome and publication.
// It reports resource availability and Git-content evidence only.
// HeldByTaskID names the task whose admission holds a busy workspace. It is
// absent when an operation holds it.
type Description struct {
	ID                    string                          `json:"id"`
	Isolation             string                          `json:"isolation"`
	State                 string                          `json:"state"`
	HeldByTaskID          string                          `json:"held_by_task_id,omitempty"`
	Path                  string                          `json:"path,omitempty"`
	PathBase64            string                          `json:"path_base64,omitempty"`
	CanonicalCwd          string                          `json:"canonical_cwd,omitempty"`
	CanonicalCwdBase64    string                          `json:"canonical_cwd_base64,omitempty"`
	SourceRoot            string                          `json:"source_root,omitempty"`
	SourceRootBase64      string                          `json:"source_root_base64,omitempty"`
	SourceChangesExcluded bool                            `json:"source_changes_excluded"`
	BaseOID               string                          `json:"base_oid,omitempty"`
	BaseRef               string                          `json:"base_ref,omitempty"`
	OperationID           string                          `json:"operation_id,omitempty"`
	Operation             *workspace.OperationResult      `json:"operation,omitempty"`
	Capture               *capturecontract.CaptureReceipt `json:"capture,omitempty"`
	NextAction            string                          `json:"next_action,omitempty"`
	ReasonCode            string                          `json:"reason_code,omitempty"`
	EvidenceState         string                          `json:"evidence_state"`
	Artifacts             []ArtifactDescription           `json:"artifacts,omitempty"`
}

// ArtifactDescription derives a usable location from immutable evidence.
// Retained describes inventory; consumers still verify length and SHA-256 when
// reading bytes. Forgetting never rewrites the underlying capture receipt.
type ArtifactDescription struct {
	Name          string `json:"name"`
	Length        int64  `json:"length"`
	SHA256        string `json:"sha256,omitempty"`
	Omitted       string `json:"omitted,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	OperationID   string `json:"operation_id"`
	Path          string `json:"path,omitempty"`
	PathBase64    string `json:"path_base64,omitempty"`
	EvidenceState string `json:"evidence_state"`
}
