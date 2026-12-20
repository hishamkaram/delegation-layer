package formfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Defaults(fields []ui.Field) []string {
	result := make([]string, len(fields))
	for i, f := range fields {
		result[i] = f.Value
	}
	return result
}
