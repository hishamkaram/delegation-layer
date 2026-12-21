package historysummary

import (
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

func Describe(value history.Progress, order history.Order) (strip, detail string) {
	state := "Discovery incomplete; ordering is recent among indexed records."
	compact := "discovery incomplete"
	if !value.Incomplete {
		state = "Last full metadata scan: " + value.LastScan.Format(time.RFC3339)
		compact = "scanned " + value.LastScan.Format(time.RFC3339)
	}
	ordering := "Order: created (unknown creation times remain unknown)."
	if order == history.OrderObserved {
		ordering = "Order: last observed (dated evidence, not creation time)."
	}
	strip = fmt.Sprintf("Dated • %s • %d indexed • %d observed • %d unobserved • %d faults • order:%s", compact, value.Indexed, value.Observed, value.Unobserved, value.Faults, order)
	detail = ordering + "\n" + fmt.Sprintf("%d indexed • %d last-observed • %d unobserved • %d faults\n%s\nMetadata search; filters: publication:committed admission:admitted liveness:ended status:timed_out; order:created or order:observed. Filters use dated catalog observations, not current global status.",
		value.Indexed, value.Observed, value.Unobserved, value.Faults, state)
	return strip, detail
}
