package checkpoint

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type checkpointDescriptionJSON CheckpointDescription

func (d CheckpointDescription) MarshalJSON() ([]byte, error) {
	if d.CwdBase64 != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	wire := checkpointDescriptionJSON(d)
	var err error
	wire.Cwd, wire.CwdBase64, err = pathwire.EncodePathJSON(d.Cwd)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *CheckpointDescription) UnmarshalJSON(data []byte) error {
	var wire checkpointDescriptionJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	var err error
	wire.Cwd, err = pathwire.DecodePathJSON(wire.Cwd, wire.CwdBase64)
	if err != nil {
		return err
	}
	wire.CwdBase64 = ""
	*d = CheckpointDescription(wire)
	return nil
}
