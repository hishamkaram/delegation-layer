package inspection

import (
	"encoding/json"

	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

// InspectionDefinition describes an optional native projection and/or a
// supervised runtime capability probe. Core owns stdin, pipes, Start/Wait,
// deadlines, projection containment, and publication.
// Project must return canonical nonsecret JSON, never native credential bytes.
// Core discards error/panic values and publishes only fixed failure codes.
type InspectionDefinition struct {
	Models           *providermodels.ModelDiscoveryDefinition     `json:"models,omitempty"`
	Revision         string                                       `json:"revision"`
	Executable       string                                       `json:"executable"`
	ExecutableSHA256 string                                       `json:"executable_sha256"`
	Arguments        []string                                     `json:"arguments"`
	Directory        string                                       `json:"directory"`
	DirectoryBase64  string                                       `json:"directory_base64,omitempty"`
	Environment      []string                                     `json:"environment"`
	OutputLimit      int64                                        `json:"output_limit"`
	Runtime          *RuntimeProbeDefinition                      `json:"runtime,omitempty"`
	Project          func(stdout []byte) (json.RawMessage, error) `json:"-"`
	Remote           *HTTPInspectionDefinition                    `json:"remote,omitempty"`
}

// RuntimeOnly reports whether the inspection carries only CLI capabilities,
// with no native projection that determines the admission policy.
func (d InspectionDefinition) RuntimeOnly() bool {
	return d.Runtime != nil && d.Models == nil && len(d.Arguments) == 0 && d.Project == nil && d.Remote == nil
}

// HTTPInspectionDefinition describes at most one core-owned HTTPS GET after
// the native read. Authorization and Project are pure and handle transient
// sensitive bytes: their errors and panics must never cross the core boundary.
// Authorization returns required=false when the native facts need no fetch;
// Project then receives status zero and no body. Headers are fixed nonsecret
// protocol fields. Credentials belong only in the transient Authorization value.
type HTTPInspectionDefinition struct {
	URL           string                                                                `json:"url"`
	Headers       map[string]string                                                     `json:"headers"`
	Authorization func(native []byte) (value string, required bool, err error)          `json:"-"`
	Project       func(native []byte, status int, body []byte) (json.RawMessage, error) `json:"-"`
}
