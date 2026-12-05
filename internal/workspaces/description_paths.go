package workspaces

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

type (
	descriptionJSON           Description
	checkpointDescriptionJSON CheckpointDescription
	artifactDescriptionJSON   ArtifactDescription
)

// MarshalJSON preserves the existing UTF8 shape; encoded companions exist only
// in the wire copy. Internal description paths retain one byte-string authority.
func (d Description) MarshalJSON() ([]byte, error) {
	if d.PathBase64 != "" || d.CanonicalCwdBase64 != "" || d.SourceRootBase64 != "" {
		return nil, task.ErrIdentityMismatch
	}
	wire := descriptionJSON(d)
	var err error
	wire.Path, wire.PathBase64, err = task.EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	wire.CanonicalCwd, wire.CanonicalCwdBase64, err = task.EncodePathJSON(d.CanonicalCwd)
	if err != nil {
		return nil, err
	}
	wire.SourceRoot, wire.SourceRootBase64, err = task.EncodePathJSON(d.SourceRoot)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *Description) UnmarshalJSON(data []byte) error {
	var wire descriptionJSON
	if err := task.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Path, err = task.DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.CanonicalCwd, err = task.DecodePathJSON(wire.CanonicalCwd, wire.CanonicalCwdBase64)
	if err != nil {
		return err
	}
	wire.SourceRoot, err = task.DecodePathJSON(wire.SourceRoot, wire.SourceRootBase64)
	if err != nil {
		return err
	}
	wire.PathBase64, wire.CanonicalCwdBase64, wire.SourceRootBase64 = "", "", ""
	*d = Description(wire)
	return nil
}

func (d CheckpointDescription) MarshalJSON() ([]byte, error) {
	if d.CwdBase64 != "" {
		return nil, task.ErrIdentityMismatch
	}
	wire := checkpointDescriptionJSON(d)
	var err error
	wire.Cwd, wire.CwdBase64, err = task.EncodePathJSON(d.Cwd)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *CheckpointDescription) UnmarshalJSON(data []byte) error {
	var wire checkpointDescriptionJSON
	if err := task.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Cwd, err = task.DecodePathJSON(wire.Cwd, wire.CwdBase64)
	if err != nil {
		return err
	}
	wire.CwdBase64 = ""
	*d = CheckpointDescription(wire)
	return nil
}

func (d ArtifactDescription) MarshalJSON() ([]byte, error) {
	if d.PathBase64 != "" {
		return nil, task.ErrIdentityMismatch
	}
	wire := artifactDescriptionJSON(d)
	var err error
	wire.Path, wire.PathBase64, err = task.EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *ArtifactDescription) UnmarshalJSON(data []byte) error {
	var wire artifactDescriptionJSON
	if err := task.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Path, err = task.DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.PathBase64 = ""
	*d = ArtifactDescription(wire)
	return nil
}
