package task

import "encoding/json"

type (
	taskRecordJSON        TaskRecord
	directoryIdentityJSON DirectoryIdentity
	policyDetailsJSON     PolicyDetails
)

func (r TaskRecord) MarshalJSON() ([]byte, error) {
	wire := taskRecordJSON(r)
	if wire.CanonicalCwdBase64 != "" {
		return nil, ErrIdentityMismatch
	}
	var err error
	wire.CanonicalCwd, wire.CanonicalCwdBase64, err = EncodePathJSON(r.CanonicalCwd)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (r *TaskRecord) UnmarshalJSON(data []byte) error {
	var wire taskRecordJSON
	if err := DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := DecodePathJSON(wire.CanonicalCwd, wire.CanonicalCwdBase64)
	if err != nil {
		return err
	}
	wire.CanonicalCwd, wire.CanonicalCwdBase64 = path, ""
	*r = TaskRecord(wire)
	return nil
}

func (d DirectoryIdentity) MarshalJSON() ([]byte, error) {
	wire := directoryIdentityJSON(d)
	if wire.PathBase64 != "" {
		return nil, ErrIdentityMismatch
	}
	var err error
	wire.Path, wire.PathBase64, err = EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *DirectoryIdentity) UnmarshalJSON(data []byte) error {
	var wire directoryIdentityJSON
	if err := DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.Path, wire.PathBase64 = path, ""
	*d = DirectoryIdentity(wire)
	return nil
}

func (p PolicyDetails) MarshalJSON() ([]byte, error) {
	wire := policyDetailsJSON(p)
	if wire.WorkspaceBase64 != "" {
		return nil, ErrIdentityMismatch
	}
	var err error
	wire.Workspace, wire.WorkspaceBase64, err = EncodePathJSON(p.Workspace)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (p *PolicyDetails) UnmarshalJSON(data []byte) error {
	var wire policyDetailsJSON
	if err := DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := DecodePathJSON(wire.Workspace, wire.WorkspaceBase64)
	if err != nil {
		return err
	}
	wire.Workspace, wire.WorkspaceBase64 = path, ""
	*p = PolicyDetails(wire)
	return nil
}
