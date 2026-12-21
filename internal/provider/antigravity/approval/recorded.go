package approval

import (
	"fmt"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

// recordedNativeApproval returns the approval a native record was admitted
// under, and refuses one the mode never granted.
func Recorded(mode string, meta taskmeta.MetaRecord) (string, error) {
	approval := meta.EffectiveConfig.Approval
	if mode == agycontract.ModeReadOnly {
		if approval != "plan" {
			return "", fmt.Errorf("%w: unknown recorded native read-only approval", agycontract.ErrUnsupportedProfile)
		}
	} else if approval != "accept-edits" && approval != Unattended {
		return "", fmt.Errorf("%w: unknown recorded native approval", agycontract.ErrUnsupportedProfile)
	}
	return approval, nil
}
