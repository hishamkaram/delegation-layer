package recordtext

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func Nonblank(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsRune(value, '\x00')
}

func ValidLifetimeToken(value string) bool {
	return Nonblank(value) && len(value) <= controlrecord.MaxControlRecordSize
}
