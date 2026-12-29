package connectorview

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/originadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"
)

// Response is additive public control data. Existing task lifecycle
// fields retain their independent authority; this envelope never replaces them.
type Response struct {
	ExecutionAssuranceFeature string                                         `json:"execution_assurance_feature,omitempty"`
	ExecutionClosurePending   executionclosure.ConnectorClosurePendingReason `json:"execution_closure_pending,omitempty"`
	ExecutionClosure          *executionclosure.ConnectorExecutionClosure    `json:"execution_closure,omitempty"`
	connectorfacts.ConnectorContextObservation
	OriginRegistered *bool                    `json:"origin_registered,omitempty"`
	Resolution       string                   `json:"resolution,omitempty"`
	Receipt          *connectorselect.Receipt `json:"receipt,omitempty"`
	CreationAttempt  string                   `json:"creation_attempt,omitempty"`
	OriginBarrier    *OriginBarrier           `json:"origin_barrier,omitempty"`
	Inventory        *origininventory.Page    `json:"inventory,omitempty"`
	ResultRange      *resultread.Range        `json:"result_range,omitempty"`
}

type OriginBarrier struct {
	GatewayID     string `json:"gateway_id"`
	RecoveryID    string `json:"recovery_id"`
	Generation    string `json:"generation"`
	AdmissionOpen bool   `json:"admission_open"`
}

func Barrier(state *originadmission.Record) *OriginBarrier {
	if state == nil {
		return nil
	}
	return &OriginBarrier{GatewayID: state.GatewayID, RecoveryID: state.RecoveryID, Generation: state.Generation, AdmissionOpen: state.AdmissionOpen}
}

// Policy is invocation-local presentation state. Only a successfully validated
// Origin load may select a Gateway projection. An Origin without a binding
// still identifies a Gateway, which selects Legacy.
type Policy uint8

const (
	Local Policy = iota
	Legacy
	Binding
)

func (policy Policy) WithOrigin(origin taskorigin.GatewayOrigin) Policy {
	if origin.Binding != "" || policy == Binding {
		return Binding
	}
	return Legacy
}

// BindingCopy deduplicates features on the output copy only.
func (r *Response) BindingCopy() *Response {
	if r == nil {
		return nil
	}
	connector := *r
	connector.Features = uniqueConnectorFeatures(r.Features)
	return &connector
}

func uniqueConnectorFeatures(features []string) []string {
	if features == nil {
		return nil
	}
	unique := make([]string, 0)
	seen := make(map[string]struct{})
	for _, feature := range features {
		if _, exists := seen[feature]; exists {
			continue
		}
		seen[feature] = struct{}{}
		unique = append(unique, feature)
	}
	return unique
}

// WithWorkspace changes only output copies after control validation.
// Legacy consumers retain their strict JSON shape even with mixed task history.
func (r *Response) WithWorkspace(include bool) *Response {
	if include || r == nil {
		return r
	}
	connector := *r
	connector.WorkspaceConstraint = nil
	connector.Receipt = projectConnectorReceipt(connector.Receipt)
	if connector.Inventory != nil {
		inventory := *connector.Inventory
		inventory.Entries = slices.Clone(inventory.Entries)
		for i := range inventory.Entries {
			inventory.Entries[i].Receipt = projectConnectorReceipt(inventory.Entries[i].Receipt)
		}
		connector.Inventory = &inventory
	}
	return &connector
}

func projectConnectorReceipt(receipt *connectorselect.Receipt) *connectorselect.Receipt {
	if receipt == nil {
		return nil
	}
	projection := *receipt
	projection.WorkspaceConstraint = nil
	return &projection
}

// Selected describes a guarded request before its connector features have been read.
func Selected(root, project string) *Response {
	return &Response{ConnectorContextObservation: connectorfacts.ConnectorContextObservation{ContractVersion: 1, Features: []string{}, RootToken: root, ProjectToken: project}}
}
