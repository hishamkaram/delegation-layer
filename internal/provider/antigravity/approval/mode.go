package approval

import (
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
)

const Unattended = "always-proceed"

func ForMode(mode string) string {
	if mode == agycontract.ModeReadOnly {
		return "plan"
	}
	return Unattended
}
