package description

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type (
	descriptionJSON Description

	artifactDescriptionJSON ArtifactDescription
)

// MarshalJSON preserves the existing UTF8 shape; encoded companions exist only
// in the wire copy. Internal description paths retain one byte-string authority.
func (d Description) MarshalJSON() ([]byte, error) {
	if d.PathBase64 != "" || d.CanonicalCwdBase64 != "" || d.SourceRootBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	wire := descriptionJSON(d)
	var err error
	wire.Path, wire.PathBase64, err = pathwire.EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	wire.CanonicalCwd, wire.CanonicalCwdBase64, err = pathwire.EncodePathJSON(d.CanonicalCwd)
	if err != nil {
		return nil, err
	}
	wire.SourceRoot, wire.SourceRootBase64, err = pathwire.EncodePathJSON(d.SourceRoot)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *Description) UnmarshalJSON(data []byte) error {
	var wire descriptionJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Path, err = pathwire.DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.CanonicalCwd, err = pathwire.DecodePathJSON(wire.CanonicalCwd, wire.CanonicalCwdBase64)
	if err != nil {
		return err
	}
	wire.SourceRoot, err = pathwire.DecodePathJSON(wire.SourceRoot, wire.SourceRootBase64)
	if err != nil {
		return err
	}
	wire.PathBase64, wire.CanonicalCwdBase64, wire.SourceRootBase64 = "", "", ""
	*d = Description(wire)
	return nil
}

func (d ArtifactDescription) MarshalJSON() ([]byte, error) {
	if d.PathBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	wire := artifactDescriptionJSON(d)
	var err error
	wire.Path, wire.PathBase64, err = pathwire.EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *ArtifactDescription) UnmarshalJSON(data []byte) error {
	var wire artifactDescriptionJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Path, err = pathwire.DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.PathBase64 = ""
	*d = ArtifactDescription(wire)
	return nil
}
