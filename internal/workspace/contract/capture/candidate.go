package capture

import (
	"fmt"
	"strings"

	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	workspaceartifact "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	workspaceuse "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

// CaptureCandidate is durable before any immutable tree ref is published.
type CaptureCandidate struct {
	SchemaVersion int                  `json:"schema_version"`
	WorkspaceID   string               `json:"workspace_id"`
	OperationID   string               `json:"operation_id"`
	Subject       workspaceuse.Subject `json:"subject"`
	BaseOID       string               `json:"base_oid"`
	ObservedHEAD  string               `json:"observed_head"`
	TreeOID       string               `json:"tree_oid"`
	SnapshotRef   string               `json:"snapshot_ref"`
	ObjectFormat  string               `json:"object_format"`
	// IndexSHA256 and Turn are absent from captures recorded before per-turn
	// observation existed; their absence never means unchanged.
	IndexSHA256 string           `json:"index_sha256,omitempty"`
	Turn        *TurnObservation `json:"turn,omitempty"`
}

// Equal is the canonical candidate equality; Turn compares by value.
func (c CaptureCandidate) Equal(other CaptureCandidate) bool {
	if (c.Turn == nil) != (other.Turn == nil) || (c.Turn != nil && *c.Turn != *other.Turn) {
		return false
	}
	c.Turn, other.Turn = nil, nil
	return c == other
}

// CaptureReceipt is core evidence, never provider completion authority.
type CaptureReceipt struct {
	LifetimeClosure   lifetimeclosure.LifetimeClosureKind `json:"lifetime_closure,omitempty"`
	SchemaVersion     int                                 `json:"schema_version"`
	WorkspaceID       string                              `json:"workspace_id"`
	OperationID       string                              `json:"operation_id"`
	Subject           workspaceuse.Subject                `json:"subject"`
	Status            string                              `json:"status"`
	ReasonCode        string                              `json:"reason_code,omitempty"`
	Candidate         *CaptureCandidate                   `json:"candidate,omitempty"`
	Artifacts         []workspaceartifact.Artifact        `json:"artifacts,omitempty"`
	TerminationSHA256 string                              `json:"termination_sha256,omitempty"`
	WorkerWaitSHA256  string                              `json:"worker_wait_sha256,omitempty"`
	UnlaunchedSHA256  string                              `json:"unlaunched_sha256,omitempty"`
}

func ValidateSource(candidate CaptureCandidate, source gitrepo.Source) error {
	if candidate.ObjectFormat != "" && candidate.ObjectFormat != source.ObjectFormat {
		return fmt.Errorf("%w: capture object format differs from source", gitrepo.ErrIdentityMismatch)
	}
	if err := gitobject.ValidateOID(candidate.BaseOID, source.ObjectFormat); err != nil {
		return fmt.Errorf("invalid capture base OID: %w", err)
	}
	if err := gitobject.ValidateOID(candidate.ObservedHEAD, source.ObjectFormat); err != nil {
		return fmt.Errorf("invalid observed checkout HEAD: %w", err)
	}
	if err := gitobject.ValidateOID(candidate.TreeOID, source.ObjectFormat); err != nil {
		return fmt.Errorf("invalid capture tree OID: %w", err)
	}
	if !strings.EqualFold(candidate.BaseOID, source.BaseOID) {
		return fmt.Errorf("%w: capture base differs from source base", gitrepo.ErrIdentityMismatch)
	}
	return nil
}
