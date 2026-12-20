package inspection

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type inspectionDefinitionJSON InspectionDefinition

func (d InspectionDefinition) MarshalJSON() ([]byte, error) {
	wire := inspectionDefinitionJSON(d)
	if wire.DirectoryBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	var err error
	wire.Directory, wire.DirectoryBase64, err = pathwire.EncodePathJSON(d.Directory)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *InspectionDefinition) UnmarshalJSON(data []byte) error {
	var wire inspectionDefinitionJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Directory, wire.DirectoryBase64)
	if err != nil {
		return err
	}
	wire.Directory, wire.DirectoryBase64 = path, ""
	*d = InspectionDefinition(wire)
	return nil
}

type runtimeProbeDefinitionJSON RuntimeProbeDefinition

func (d RuntimeProbeDefinition) MarshalJSON() ([]byte, error) {
	wire := runtimeProbeDefinitionJSON(d)
	if wire.DirectoryBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	var err error
	wire.Directory, wire.DirectoryBase64, err = pathwire.EncodePathJSON(d.Directory)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *RuntimeProbeDefinition) UnmarshalJSON(data []byte) error {
	var wire runtimeProbeDefinitionJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Directory, wire.DirectoryBase64)
	if err != nil {
		return err
	}
	wire.Directory, wire.DirectoryBase64 = path, ""
	*d = RuntimeProbeDefinition(wire)
	return nil
}

type runtimeCapabilityContractJSON runtimeCapabilityContract

func (d runtimeCapabilityContract) MarshalJSON() ([]byte, error) {
	wire := runtimeCapabilityContractJSON(d)
	if wire.DirectoryBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	var err error
	wire.Directory, wire.DirectoryBase64, err = pathwire.EncodePathJSON(d.Directory)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *runtimeCapabilityContract) UnmarshalJSON(data []byte) error {
	var wire runtimeCapabilityContractJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Directory, wire.DirectoryBase64)
	if err != nil {
		return err
	}
	wire.Directory, wire.DirectoryBase64 = path, ""
	*d = runtimeCapabilityContract(wire)
	return nil
}

type runtimeIndependentProbeContractJSON runtimeIndependentProbeContract

func (d runtimeIndependentProbeContract) MarshalJSON() ([]byte, error) {
	wire := runtimeIndependentProbeContractJSON(d)
	if wire.DirectoryBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	var err error
	wire.Directory, wire.DirectoryBase64, err = pathwire.EncodePathJSON(d.Directory)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *runtimeIndependentProbeContract) UnmarshalJSON(data []byte) error {
	var wire runtimeIndependentProbeContractJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Directory, wire.DirectoryBase64)
	if err != nil {
		return err
	}
	wire.Directory, wire.DirectoryBase64 = path, ""
	*d = runtimeIndependentProbeContract(wire)
	return nil
}

type runtimeIndependentInspectionContractJSON runtimeIndependentInspectionContract

func (d runtimeIndependentInspectionContract) MarshalJSON() ([]byte, error) {
	wire := runtimeIndependentInspectionContractJSON(d)
	if wire.DirectoryBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	var err error
	wire.Directory, wire.DirectoryBase64, err = pathwire.EncodePathJSON(d.Directory)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *runtimeIndependentInspectionContract) UnmarshalJSON(data []byte) error {
	var wire runtimeIndependentInspectionContractJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Directory, wire.DirectoryBase64)
	if err != nil {
		return err
	}
	wire.Directory, wire.DirectoryBase64 = path, ""
	*d = runtimeIndependentInspectionContract(wire)
	return nil
}
