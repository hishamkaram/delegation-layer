package retirement

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type RetirementReport struct {
	Role          remotedata.Role     `json:"role"`
	LayoutVersion int                 `json:"layout_version"`
	Retirable     bool                `json:"retirable"`
	Applied       bool                `json:"applied"`
	AlreadyDone   bool                `json:"already_done"`
	Blockers      []string            `json:"blockers"`
	Families      []remotedata.Family `json:"families"`
}

// PreviewRetirement grants no mutation authority and creates no filesystem data.
func PreviewRetirement(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role) (report RetirementReport, resultErr error) {
	report.Role = role
	report.Families = remotedata.Families(role)
	if role == remotedata.Origin {
		without, e := bytejournal.OriginWithoutSnapshot(ctx, reader, id)
		if e != nil {
			return report, e
		}
		if without {
			report.Families = []remotedata.Family{}
			report.Retirable = true
			report.Blockers = []string{}
			return report, nil
		}
	}
	layout, err := bytejournal.CurrentLayout(ctx, reader, id, role)
	if err != nil {
		return report, err
	}
	report.LayoutVersion = remotedata.LayoutVersion(layout)
	report.Blockers, err = eligibility.Blockers(ctx, reader, id, role, layout, false)
	report.Retirable = err == nil && len(report.Blockers) == 0
	return report, err
}
