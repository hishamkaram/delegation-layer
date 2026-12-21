package usage

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/measure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type (
	FamilyUsage struct {
		Family       remotedata.Family `json:"family"`
		Path         string            `json:"path"`
		Bytes        int64             `json:"bytes"`
		Entries      int               `json:"entries"`
		Availability string            `json:"availability"`
		Truncated    bool              `json:"truncated,omitempty"`
	}
	UsageReport struct {
		Role          remotedata.Role `json:"role"`
		LayoutVersion int             `json:"layout_version"`
		ObservedAt    string          `json:"observed_at"`
		Families      []FamilyUsage   `json:"families"`
		Retired       bool            `json:"retired"`
	}
)

func Usage(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role) (report UsageReport, resultErr error) {
	report.Role = role
	report.Families = []FamilyUsage{}
	report.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if role == remotedata.Origin {
		without, e := bytejournal.OriginWithoutSnapshot(ctx, reader, id)
		if e != nil {
			return report, e
		}
		if without {
			report.Families = []FamilyUsage{}
			return report, nil
		}
	}
	layout, err := bytejournal.CurrentLayout(ctx, reader, id, role)
	if task.RecordAbsent(err) && role == remotedata.Origin {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	report.LayoutVersion = remotedata.LayoutVersion(layout)
	_, report.Retired, err = tombstone.ReadRetirement(ctx, reader, id, role)
	if err != nil {
		return report, err
	}
	for _, family := range remotedata.Families(role) {
		loc := remotedata.Location{Root: reader.Root(), RootID: reader.RootID(), TaskID: id, Layout: layout, Family: family, Role: role}
		observed, e := observeFamilyUsage(ctx, loc, report.Retired)
		report.Families = append(report.Families, observed)
		if e != nil {
			return report, e
		}
	}
	return report, nil
}

func observeFamilyUsage(ctx context.Context, loc remotedata.Location, retired bool) (FamilyUsage, error) {
	observed := FamilyUsage{Family: loc.Family, Availability: "available"}
	path, err := remotedata.Path(loc.Layout, loc.Root, loc.RootID, loc.TaskID, loc.Family)
	observed.Path = path
	if err != nil {
		return observed, err
	}
	root, err := remotedata.Open(loc.Layout, loc.Root, loc.RootID, loc.TaskID, loc.Family, false)
	if task.RecordAbsent(err) {
		observed.Availability = "absent"
		if retired {
			observed.Availability = "retired"
		}
		return observed, nil
	}
	if err != nil {
		return observed, err
	}
	measured, err := measure.Measure(ctx, root, filepaths.MaxEntries)
	observed.Bytes, observed.Entries, observed.Truncated = measured.Bytes, measured.Entries, measured.Truncated
	if measured.Changed {
		observed.Availability = "changed"
	}
	return observed, errors.Join(err, root.Close())
}
