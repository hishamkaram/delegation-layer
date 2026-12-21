package project

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
)

const DefaultID = "default-cli-project"

// validateDefaultProject accepts the observed sparse default CLI project only.
// A project with resources or permission overrides needs its own verified
// schema/profile; it cannot inherit this baseline's policy assumptions. The implicit
// cwd behavior of this exact empty-resource shape still needs the native gate.
func ValidateDefault(data []byte) error {
	if !utf8.Valid(data) || controlrecord.ValidateJSONStructure(data) != nil {
		return agycontract.PolicyError("invalid project JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || len(fields) != 3 {
		return agycontract.PolicyError("unsupported project fields")
	}
	for _, key := range []string{"id", "name", "projectResources"} {
		if _, ok := fields[key]; !ok {
			return agycontract.PolicyError("missing exact project field")
		}
	}
	var id, name string
	if err := json.Unmarshal(fields["id"], &id); err != nil || id != DefaultID {
		return agycontract.PolicyError("unsupported project identity")
	}
	if err := json.Unmarshal(fields["name"], &name); err != nil || strings.TrimSpace(name) == "" || strings.ContainsRune(name, '\x00') {
		return agycontract.PolicyError("invalid project display name")
	}
	return validateEmptyProjectResources(fields["projectResources"])
}

func validateEmptyProjectResources(data []byte) error {
	resources := bytes.TrimSpace(data)
	var members map[string]json.RawMessage
	if len(resources) == 0 || resources[0] != '{' || json.Unmarshal(resources, &members) != nil || len(members) != 0 {
		return agycontract.PolicyError("project resources or extra folders are unsupported")
	}
	return nil
}
